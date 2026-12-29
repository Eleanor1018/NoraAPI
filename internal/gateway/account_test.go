package gateway

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type accountStub struct {
	usageRunner
	current atomic.Pointer[account.Snapshot]
}

func (s *accountStub) AccountStatus() *account.Snapshot { return s.current.Load() }

func TestAccountHealthAcrossTransports(t *testing.T) {
	tokens(t)
	for _, provider := range []string{"codex", "claude", "gemini", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			for _, reverse := range []bool{false, true} {
				t.Run(map[bool]string{false: "http", true: "reverse"}[reverse], func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
					defer cancel()
					source := new(accountStub)
					source.current.Store(&account.Snapshot{Login: account.LoginRequired, CheckedAt: 10})
					id := worker.Identity{ID: "home", AuthMode: account.Subscription, Provider: provider, Seat: "s", Model: "model"}
					key := os.Getenv("SECRET")
					handler := worker.Handler(id, key, source)
					cfg := strings.Replace(reverseConfig, `"provider":"codex"`, `"provider":"`+provider+`","auth_mode":"subscription"`, 1)
					if !reverse {
						r := httptest.NewServer(handler)
						defer r.Close()
						cfg = strings.Replace(cfg, `"connection":"reverse"`, `"connection":"http","url":"`+r.URL+`"`, 1)
					}
					g, err := Load(strings.NewReader(cfg))
					if err != nil {
						t.Fatal(err)
					}
					g.Monitor(ctx)
					h := g.Handler(nil)
					srv := httptest.NewServer(h)
					defer srv.Close()
					run, stop := context.WithCancel(ctx)
					defer stop()
					if reverse {
						go tunnel.Connect(run, srv.URL, id.ID, key, handler)
					}
					wait := func(online, ready bool) {
						t.Helper()
						for ctx.Err() == nil {
							w := g.pool.Status().Workers[0]
							if w.Online == online && w.Healthy == ready && (w.Account != nil) == online {
								return
							}
							time.Sleep(10 * time.Millisecond)
						}
						t.Fatal("missing health transition", online, ready)
					}
					wait(true, false)
					w := call(h, "GET", "/admin/api/status", "ADMIN", "")
					if !strings.Contains(w.Body.String(), `"login":"login_required"`) {
						t.Fatal("account unavailable in admin status")
					}
					const prompt = `{"model":"model","input":"private-input","stream":true}`
					if call(h, "POST", "/v1/responses", "KEY", prompt).Code != 503 {
						t.Fatal("routed to a logged out account")
					}
					listed := true
					source.current.Store(&account.Snapshot{Login: account.Verified, CheckedAt: 20, Listed: &listed})
					wait(true, true)
					out := call(h, "POST", "/v1/responses", "KEY", prompt)
					if out.Code != 200 || !out.Flushed || !strings.Contains(out.Body.String(), "private-output") || !strings.Contains(out.Body.String(), "response.completed") {
						t.Fatal("missing completed subscription stream", out.Code)
					}
					p := requestLog(t, h, "?request_id="+out.Header().Get("X-Request-ID"), "private-", key)
					if len(p.Items) != 1 || p.Items[0].Provider != provider || p.Items[0].FirstMS == nil || p.Summary.Completed != 1 || p.Summary.TotalTokens != 13 {
						t.Fatal("missing subscription trace or usage")
					}
					if reverse {
						stop()
						wait(false, false)
					}
				})
			}
		})
	}
}

func TestAntigravityTextOnlyIngress(t *testing.T) {
	tokens(t)
	id := worker.Identity{ID: "home", Provider: "antigravity", Seat: "s", Model: "model"}
	// This worker sends a tool call after its first delta, even when the
	// client did not offer tools. It must never reach the public stream.
	srv := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), stub{}))
	defer srv.Close()
	cfg := strings.NewReplacer(`"provider":"codex"`, `"provider":"antigravity"`,
		`"connection":"reverse"`, `"connection":"http","url":"`+srv.URL+`"`).Replace(reverseConfig)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	listed := true
	g.pool.ObserveRunner(id.ID, &account.Snapshot{Login: account.Verified, Listed: &listed, CheckedAt: 1}, true)
	h := g.Handler(nil)
	newKey(t, h, "CLIENT", `"project":"`+newProject(t, h, "agy")+`","models":["model"]`)
	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1/messages/count_tokens"} {
		if got := call(h, "POST", path, "CLIENT", `{"model":"model"}`).Code; got != 404 {
			t.Errorf("%s got %d", path, got)
		}
	}
	if call(h, "POST", "/v1beta/models/model:generateContent", "CLIENT", "{}").Code != 400 ||
		!strings.Contains(call(h, "GET", "/v1beta/models", "CLIENT", "").Body.String(), "models/model") {
		t.Fatal("missing Gemini text route or accepted empty input")
	}
	stream := call(h, "POST", "/v1beta/models/model:streamGenerateContent?alt=sse", "CLIENT", `{"contents":[{"parts":[{"text":"hi"}]}]}`)
	data := stream.Body.String()
	if stream.Code != 200 || !strings.Contains(data, "UNAVAILABLE") || strings.Contains(data, "functionCall") ||
		strings.Contains(data, "exec") || strings.Contains(data, "STOP") {
		t.Fatal("untrusted tool event escaped the native stream", data)
	}
	const tools = `{"model":"model","input":"hi","tools":[{"type":"function","name":"exec"}]}`
	if got := call(h, "POST", "/v1/responses", "CLIENT", tools).Code; got != 400 {
		t.Fatal("accepted dynamic tools", got)
	}
	out := call(h, "POST", "/v1/responses", "CLIENT", `{"model":"model","input":"hi","stream":true}`)
	body := out.Body.String()
	if out.Code != 200 || !strings.Contains(body, "response.failed") || strings.Contains(body, "tool_call") ||
		strings.Contains(body, "exec") || strings.Contains(body, "response.completed") {
		t.Fatal("untrusted tool event escaped the Runner", body)
	}
}
