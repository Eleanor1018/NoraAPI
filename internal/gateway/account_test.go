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
