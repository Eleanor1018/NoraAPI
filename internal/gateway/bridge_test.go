package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type bridgeStub struct{ hits atomic.Int32 }

func (s *bridgeStub) Run(_ context.Context, req turn.Request, emit turn.Emit) error {
	s.hits.Add(1)
	if req.Model != "model" || len(req.Input) != 1 {
		return turn.ErrInvalid
	}
	if err := emit(turn.Event{Delta: "hello"}); err != nil {
		return err
	}
	if strings.Contains(string(req.Input[0]), "fail") {
		return errors.New("private failure")
	}
	count := int64(12)
	return emit(turn.Event{Usage: &telemetry.Usage{Input: &count}})
}

func TestCodexNativeIngress(t *testing.T) {
	tokens(t)
	stub := &bridgeStub{}
	runner := httptest.NewServer(worker.Handler(worker.Identity{ID: "pod", Seat: "s", Model: "model"}, os.Getenv("SECRET"), stub))
	defer runner.Close()
	g, err := Load(strings.NewReader(strings.Replace(config, "http://localhost:9000", runner.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	g.pool.Observe("pod", true)
	h := g.Handler(nil)
	project := newProject(t, h, "bridge")
	id := newKey(t, h, "CLIENT", `"models":["model"],"project":"`+project+`","max_concurrency":1`)
	const user = `{"contents":[{"role":"user","parts":[{"text":"private"}]}]}`
	const msg = `{"model":"model","stream":true,"max_tokens":16,"messages":[{"role":"user","content":"private"}]}`
	for _, tc := range []struct {
		protocol, path, body, end string
		stream                    bool
	}{
		{"anthropic", "/v1/messages?beta=true", msg, "message_stop", true},
		{"anthropic", "/v1/messages", strings.Replace(msg, "true", "false", 1), "end_turn", false},
		{"gemini", "/v1beta/models/model:streamGenerateContent?alt=sse", user, "STOP", true},
		{"gemini", "/v1/models/model:generateContent", user, "STOP", false},
	} {
		for _, fail := range []bool{false, true} {
			payload := tc.body
			if fail {
				payload = strings.Replace(payload, "private", "private-fail", 1)
			}
			r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(payload))
			header := "X-Api-Key"
			if tc.protocol == "gemini" {
				header = "X-Goog-Api-Key"
			}
			r.Header.Set(header, os.Getenv("CLIENT"))
			out := httptest.NewRecorder()
			h.ServeHTTP(out, r)
			text := out.Body.String()
			code := 200
			if fail && !tc.stream {
				code = 503
			}
			if out.Code != code || out.Flushed != tc.stream || strings.Contains(text, "private") || strings.Contains(text, tc.end) == fail || strings.Contains(text, "error") != fail || !fail && !strings.Contains(text, "hello") {
				t.Fatalf("%s fail=%t HTTP %d %s", tc.path, fail, out.Code, text)
			}
			rows := requestLog(t, h, "?request_id="+out.Header().Get("X-Request-ID"), "private", os.Getenv("CLIENT")).Items
			if len(rows) != 1 {
				t.Fatalf("request logged %d times", len(rows))
			}
			rec := rows[0]
			if rec.KeyID != id || rec.Protocol != tc.protocol || rec.Backend != "pod" || rec.Provider != "codex" || rec.Stream != tc.stream || (rec.Outcome == telemetry.Completed) == fail || !fail && (rec.Usage.Input == nil || *rec.Usage.Input != 12) {
				t.Fatalf("incorrect record %+v", rec)
			}
		}
	}
	if call(h, "POST", "/v1beta/models/model:generateContent", "CLIENT", `{"model":"other"}`).Code != 400 {
		t.Fatal("body overrode path model")
	}
	if call(h, "DELETE", "/admin/api/keys/"+id, "ADMIN", "").Code != 204 || call(h, "POST", "/v1/messages", "CLIENT", msg).Code != 401 || stub.hits.Load() != 8 {
		t.Fatal("unexpected worker call")
	}

	// A feature probe must not spend the only generation on a 1 RPM key.
	newKey(t, h, "ONE", `"models":["model"],"rpm":1,"max_concurrency":1`)
	for _, step := range []struct {
		path string
		want int
	}{
		{"/v1/messages/count_tokens", 404},
		{"/v1/messages", 200},
		{"/v1/messages/count_tokens", 404},
		{"/v1/messages", 429},
	} {
		if got := call(h, "POST", step.path, "ONE", msg).Code; got != step.want {
			t.Fatalf("%s status %d, want %d", step.path, got, step.want)
		}
	}
	if stub.hits.Load() != 9 {
		t.Fatal("counted via inference")
	}
}

// Cancel after the first visible content, while the Runner is still waiting.
// A buffered bridge would stall and a fake success would obscure cancellation.
func TestNativeStreamCancellation(t *testing.T) {
	const messages = `{"model":"model","stream":true,"messages":[{"role":"user","content":"hello"}]}`
	const contents = `{"contents":[{"parts":[{"text":"hello"}]}]}`
	const geminiPath = "/v1beta/models/model:streamGenerateContent?alt=sse"
	for _, tc := range []struct{ provider, path, body string }{
		{"codex", "/v1/messages", messages},
		{"codex", geminiPath, contents},
		{"claude", "/v1/messages", messages},
		{"gemini", geminiPath, contents},
		{"antigravity", geminiPath, contents},
	} {
		t.Run(tc.provider+tc.path, func(t *testing.T) {
			tokens(t)
			stopped := make(chan struct{})
			pod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(stopped)
				_, _ = io.Copy(io.Discard, r.Body)
				_, _ = io.WriteString(w, "{\"event\":{\"delta\":\"partial\"}}\n")
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(4 * time.Second):
					t.Error("Runner was not cancelled")
				}
			}))
			defer pod.Close()
			g := nativeSubscription(t, tc.provider, "model", pod.URL)
			h := g.Handler(nil)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, "POST", tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
			out := &cancelBridgeStream{httptest.NewRecorder(), cancel}
			h.ServeHTTP(out, req)
			body := out.Body.String()
			if !strings.Contains(body, "partial") || strings.Contains(body, "message_stop") || strings.Contains(body, "STOP") || strings.Contains(body, `"error"`) {
				t.Fatal("invalid stream on cancel", out.Body.String())
			}
			select {
			case <-stopped:
			case <-time.After(time.Second):
				t.Fatal("Runner kept processing")
			}
			rows := requestLog(t, h, "?request_id="+out.Header().Get("X-Request-ID")).Items
			if len(rows) != 1 || rows[0].Outcome != telemetry.Cancelled || rows[0].Transport != "cancelled" || g.pool.Status().Seats[0].Active != 0 {
				t.Fatalf("cancellation failed: %+v", rows)
			}
		})
	}
}

type cancelBridgeStream struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelBridgeStream) Flush() {
	w.ResponseRecorder.Flush()
	if strings.Contains(w.Body.String(), "partial") {
		w.cancel()
	}
}
