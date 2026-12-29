package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A loopback Chat Completions client owns the file and the tool. Both
// generations traverse the public HTTP listener and the direct API adapter.
func TestDeepSeekClientToolRoundTrip(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "synthetic-deepseek-key")
	const path = "/v1/chat/completions"
	const user = `{"role":"user","content":"private-request"}`
	const tools = `[{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{"file":{"type":"string"}},"required":["file"]}}}]`
	const assistant = `{"role":"assistant","content":null,"reasoning_content":"private-reasoning","tool_calls":[{"id":"call_private","type":"function","function":{"name":"read","arguments":"{\"file\":\"sample.txt\"}"}}]}`
	const reply = `{"choices":[{"index":0,"message":` + assistant + `,"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":8,"completion_tokens":2,"total_tokens":10,"prompt_cache_hit_tokens":0}}`
	const tail = `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":15,"completion_tokens":3,"total_tokens":18,"prompt_cache_hit_tokens":8,"prompt_cache_miss_tokens":7}}

data: [DONE]

`
	dir := t.TempDir()
	marker := rand.Text()
	if err := os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	first := fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", marker)
	received := make(chan struct{})
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model    string
			Tools    json.RawMessage
			Thinking struct{ Type string }
			Stream   bool
			Options  struct {
				Usage bool `json:"include_usage"`
			} `json:"stream_options"`
			Messages []json.RawMessage
		}
		if r.Method != "POST" || r.URL.String() != path || r.Header.Get("Authorization") != "Bearer "+os.Getenv("UPSTREAM") ||
			r.Header.Get("Cookie") != "" || r.Header.Get("X-Session-Id") != "" ||
			json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "deepseek-chat" || string(in.Tools) != tools ||
			in.Thinking.Type != "enabled" || len(in.Messages) == 0 || string(in.Messages[0]) != user {
			t.Error("unexpected upstream route, credentials or payload")
			w.WriteHeader(400)
			return
		}
		switch hits.Add(1) {
		case 1:
			if len(in.Messages) != 1 || in.Stream {
				t.Error("unexpected initial history")
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Set-Cookie", "private=upstream")
			_, _ = io.WriteString(w, reply)
		case 2:
			want := fmt.Sprintf(`{"role":"tool","tool_call_id":"call_private","content":%q}`, marker)
			if !in.Stream || !in.Options.Usage || len(in.Messages) != 3 || string(in.Messages[1]) != assistant || string(in.Messages[2]) != want {
				t.Error("lost thinking history, tool pairing, client output or stream options")
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, first)
			w.(http.Flusher).Flush()
			select {
			case <-received:
				_, _ = io.WriteString(w, tail)
			case <-r.Context().Done():
				t.Error("first delta never reached client")
			}
		default:
			t.Error("unexpected generation or replay")
			w.WriteHeader(400)
		}
	}))
	defer upstream.Close()
	cfg := strings.NewReplacer("responses", "chat_completions", "vendor", "deepseek", "org/model", "deepseek-chat").Replace(fmt.Sprintf(apiOnly, upstream.URL))
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	key := newKey(t, h, "CLIENT", `"models":["paid"],"max_concurrency":1`)
	gateway := httptest.NewServer(h)
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	post := func(messages, options string) *http.Response {
		t.Helper()
		body := `{"model":"paid","thinking":{"type":"enabled"},"tools":` + tools + `,"messages":[` + messages + `]` + options + `}`
		req, err := http.NewRequestWithContext(ctx, "POST", gateway.URL+path+"?private=query", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+os.Getenv("CLIENT"))
		req.Header.Set("X-Session-Id", "private-thread")
		req.Header.Set("Cookie", "private=client")
		resp, err := gateway.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || resp.Header.Get("Set-Cookie") != "" || resp.Header.Get("X-Request-ID") == "" {
			resp.Body.Close()
			t.Fatalf("unexpected gateway response %d", resp.StatusCode)
		}
		return resp
	}
	start := post(user, "")
	data, err := io.ReadAll(start.Body)
	start.Body.Close()
	var result struct {
		Choices []struct{ Message json.RawMessage }
	}
	if err != nil || string(data) != reply || json.Unmarshal(data, &result) != nil || len(result.Choices) != 1 {
		t.Fatal("tool response changed in transit")
	}
	message := result.Choices[0].Message
	output := readClientFixture(t, dir, message)
	history := user + "," + string(message) + "," + output
	end := post(history, `,"stream":true,"stream_options":{"include_usage":true}`)
	defer end.Body.Close()
	buf := make([]byte, len(first))
	if _, err := io.ReadFull(end.Body, buf); err != nil || string(buf) != first {
		t.Fatal("missing or buffered first SSE delta", err)
	}
	close(received)
	data, err = io.ReadAll(end.Body)
	if err != nil || string(data) != tail {
		t.Fatal("SSE usage or completion changed")
	}
	page := requestLog(t, h, "", marker, "private", "sample.txt", os.Getenv("CLIENT"), os.Getenv("UPSTREAM"))
	if hits.Load() != 2 || g.pool.Status().Seats[0].Active != 0 || len(page.Items) != 2 || page.Summary.Completed != 2 ||
		page.Summary.CachedTokens != 8 || page.Summary.TotalTokens != 28 {
		t.Fatalf("unexpected calls or usage %+v", page.Summary)
	}
	for i, want := range []struct {
		resp   *http.Response
		stream bool
		reason string
	}{{end, true, "stop"}, {start, false, "tool_calls"}} {
		row := page.Items[i]
		if row.ID != want.resp.Header.Get("X-Request-ID") || row.Provider != "deepseek" || row.Protocol != "chat_completions" ||
			row.Model != "paid" || row.KeyID != key || row.FirstMS == nil || row.Stream != want.stream || row.Reason != want.reason {
			t.Fatalf("unexpected trace %+v", row)
		}
	}
}

func readClientFixture(t *testing.T, dir string, message json.RawMessage) string {
	t.Helper()
	var msg struct {
		Calls []struct {
			ID, Type string
			Function struct{ Name, Arguments string }
		} `json:"tool_calls"`
	}
	if json.Unmarshal(message, &msg) != nil || len(msg.Calls) != 1 {
		t.Fatal("missing tool request")
	}
	tool := msg.Calls[0]
	var args struct{ File string }
	if tool.Type != "function" || tool.ID == "" || tool.Function.Name != "read" || json.Unmarshal([]byte(tool.Function.Arguments), &args) != nil || args.File != "sample.txt" {
		t.Fatal("unapproved client operation")
	}
	local, err := os.ReadFile(filepath.Join(dir, args.File))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`{"role":"tool","tool_call_id":%q,"content":%q}`, tool.ID, local)
}
