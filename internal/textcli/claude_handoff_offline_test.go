//go:build darwin

package textcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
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

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// The two calls have separate request lifetimes. Only the client handles
// the file, and the marker is generated after the first call has returned.
func TestClaudeSDKOfflineHandoff(t *testing.T) {
	for _, mode := range []string{"resume", "changed-account", "close", "gateway"} {
		t.Run(mode, func(t *testing.T) { offlineClaudeHandoff(t, mode) })
	}
}

func offlineClaudeHandoff(t *testing.T, mode string) {
	clientFile := filepath.Join(t.TempDir(), "client-only")
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		var req struct {
			Tools    []struct{ Name string }
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err != nil || r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer "+sdkFakeKey || r.Header.Get("X-Api-Key") != "" ||
			!bytes.Contains(raw, []byte("FIXTURE_INPUT")) || json.Unmarshal(raw, &req) != nil || len(req.Tools) != 1 ||
			req.Tools[0].Name != sdkName || len(req.Messages) == 0 {
			t.Error("unexpected request or tool inventory")
			w.WriteHeader(400)
			return
		}
		hit := hits.Add(1)
		switch hit {
		case 1:
			if _, err := os.Stat(clientFile); !os.IsNotExist(err) {
				t.Error("client marker already exists")
			}
		case 2:
			data, err := os.ReadFile(clientFile)
			last := req.Messages[len(req.Messages)-1]
			var blocks []struct {
				Type    string
				ID      string `json:"tool_use_id"`
				Error   bool   `json:"is_error"`
				Content []messageText
			}
			if err != nil || len(data) == 0 || last.Role != "user" || json.Unmarshal(last.Content, &blocks) != nil || len(blocks) != 1 ||
				blocks[0].Type != "tool_result" || blocks[0].ID != "toolu_fixture" || blocks[0].Error ||
				!claudeWireResult(blocks[0].Content, string(data)) {
				t.Error("client result missing or changed")
			}
		default:
			t.Error("replayed inference")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		claudeOfflineSSE(w, mode, "", hit)
	}))
	defer origin.Close()
	r := offlineClaude(t, origin.URL, false).WithClaudeSDK()
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if mode == "gateway" {
		escapedClaudeGateway(t, ctx, r, clientFile)
		if hits.Load() != 2 {
			t.Fatal("wrong upstream count")
		}
		return
	}
	q := turn.Request{Scope: strings.Repeat("a", 64), Model: sdkModel, Input: []json.RawMessage{turn.TextMessage("user", "FIXTURE_INPUT")},
		Tools: []json.RawMessage{json.RawMessage(sdkDeclaration)}}
	var call turn.Call
	var calls int
	var text string
	emit := func(e turn.Event) error {
		if e.Call != nil {
			calls++
			call = *e.Call
		}
		text += e.Delta
		return nil
	}
	first, endFirst := context.WithCancel(ctx)
	err := r.RunObserved(first, q, emit, []string{sdkModel}, nil)
	endFirst()
	if err != nil || hits.Load() != 1 || calls != 1 || call.ID != "toolu_fixture" || call.Name != "client" ||
		call.Arguments != `{"value":"fixture"}` || text != "" {
		t.Fatalf("unexpected handoff: err=%v calls=%d requests=%d", err, calls, hits.Load())
	}
	other := q
	other.Scope = strings.Repeat("b", 64)
	if err := r.RunObserved(ctx, other, emit, []string{sdkModel}, nil); !errors.Is(err, turn.ErrBusy) || hits.Load() != 1 {
		t.Fatal("foreign conversation was not backpressured", err)
	}
	if mode == "close" {
		r.Close()
		s, err := r.openSession(sdkModel)
		if err != nil {
			t.Fatal("failed to reclaim suspended profile", err)
		}
		s.close()
		if hits.Load() != 1 {
			t.Fatal("resumed after close")
		}
		return
	}
	if err := os.WriteFile(clientFile, []byte(rand.Text()), 0600); err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(clientFile)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := json.Marshal(map[string]string{"type": "function_call", "call_id": call.ID, "name": call.Name, "arguments": call.Arguments})
	result, _ := json.Marshal(map[string]string{"type": "function_call_output", "call_id": call.ID, "output": string(marker)})
	q.Input = append(q.Input, c, result)
	other.Input = q.Input
	if err := r.RunObserved(ctx, other, emit, []string{sdkModel}, nil); !errors.Is(err, turn.ErrInvalid) || hits.Load() != 1 {
		t.Fatal("foreign result was accepted", err)
	}
	if mode == "changed-account" {
		if err := os.WriteFile(filepath.Join(filepath.Dir(r.Binary), "account-changed"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := r.RunObserved(ctx, q, emit, []string{sdkModel}, nil); !errors.Is(err, account.ErrMismatch) || calls != 1 || text != "" || hits.Load() != 1 {
			t.Fatalf("resumed after account change: err=%v requests=%d", err, hits.Load())
		}
		return
	}
	if err := r.RunObserved(ctx, q, emit, []string{sdkModel}, nil); err != nil || calls != 1 || text != "SDK_OK" || hits.Load() != 2 {
		t.Fatalf("unexpected continuation: err=%v calls=%d requests=%d", err, calls, hits.Load())
	}
	checks, err := os.ReadFile(filepath.Join(filepath.Dir(r.Binary), "checks"))
	if err != nil || strings.Count(string(checks), "checked\n") != 2 {
		t.Fatal("expected one identity check per request")
	}
	if err := r.RunObserved(ctx, q, emit, []string{sdkModel}, nil); !errors.Is(err, turn.ErrInvalid) || hits.Load() != 2 || text != "SDK_OK" || calls != 1 {
		t.Fatalf("unexpected replay: err=%v calls=%d requests=%d", err, calls, hits.Load())
	}
}

// The CLI confirms the exact result in its user frame. On the API wire
// 2.1.309 may append a newline and a separate system reminder. Match the
// whole first text block, never a substring of the request or a later block.
func claudeWireResult(parts []messageText, marker string) bool {
	switch len(parts) {
	case 1:
		return parts[0] == (messageText{"text", marker})
	case 2:
		reminder := strings.TrimSpace(parts[1].Text)
		return parts[0] == (messageText{"text", marker + "\n"}) && parts[1].Type == "text" &&
			strings.HasPrefix(reminder, "<system-reminder>") && strings.HasSuffix(reminder, "</system-reminder>")
	default:
		return false
	}
}

// Exercise the actual JSON round trip. The CLI sends literal HTML characters,
// whereas the Messages codec escapes them when it encodes the tool input.
func escapedClaudeGateway(t *testing.T, ctx context.Context, r Runner, clientFile string) {
	t.Helper()
	id := worker.Identity{ID: "test", Provider: "claude", Seat: "s", Model: sdkModel, AuthMode: account.Subscription, ClaudeSDK: true}
	for _, k := range []string{"OPERATOR", "PLATFORM", "INSTANCE"} {
		t.Setenv(k, rand.Text()+rand.Text())
	}
	m := account.Monitor(ctx, r, id.Provider, id.Model, time.Minute)
	defer m.Close()
	server := httptest.NewServer(worker.Handler(id, os.Getenv("INSTANCE"), m))
	defer server.Close()
	g, err := gateway.Load(strings.NewReader(fmt.Sprintf(`{"admin_env":"OPERATOR","queue_limit":3,"wait_seconds":3,
 "seats":[{"id":"s","capacity":1,"key_env":"PLATFORM"}],
 "backends":[{"id":"test","kind":"runner","provider":"claude","model":%q,"seat":"s","protocol":"responses","connection":"http","url":%q,"secret_env":"INSTANCE","auth_mode":"subscription","claude_sdk":true}]}`, sdkModel, server.URL)))
	if err != nil {
		t.Fatal(err)
	}
	watch, stop := context.WithCancel(ctx)
	defer stop()
	g.Monitor(watch)
	h := g.Handler(nil)
	send := func(method, path, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+os.Getenv(key))
		req.Header.Set("Thread-Id", "escaped-input")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		return out
	}
	for !strings.Contains(send("GET", "/admin/api/status", "OPERATOR", "").Body.String(), `"healthy":true`) {
		if ctx.Err() != nil {
			t.Fatal("runner did not report ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	const prefix = `{"model":"` + sdkModel + `","tools":[{"name":"client","input_schema":{"type":"object","properties":{"value":{"type":"string"}}}}],"messages":[{"role":"user","content":"FIXTURE_INPUT"}`
	out := send("POST", "/v1/messages", "PLATFORM", prefix+"]}")
	var reply struct{ Content json.RawMessage }
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &reply) != nil || !bytes.Contains(reply.Content, []byte(`\u0026`)) {
		t.Fatalf("expected an escaped tool declaration, HTTP %d", out.Code)
	}
	marker := rand.Text()
	if err := os.WriteFile(clientFile, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	body := prefix + fmt.Sprintf(`,{"role":"assistant","content":%s},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fixture","content":%q}]}]}`, reply.Content, marker)
	if result := send("POST", "/v1/messages", "PLATFORM", body); result.Code != 200 || !strings.Contains(result.Body.String(), "SDK_OK") {
		t.Fatalf("continuation failed, HTTP %d", result.Code)
	}
}
