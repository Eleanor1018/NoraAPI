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
	stub
	current atomic.Pointer[account.Snapshot]
}

func (s *accountStub) AccountStatus() *account.Snapshot { return s.current.Load() }

func TestAccountHealthAcrossTransports(t *testing.T) {
	tokens(t)
	for _, provider := range []string{"codex", "claude", "gemini"} {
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
					srv := httptest.NewServer(g.Handler(nil))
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
					r := httptest.NewRequest("GET", "/admin/api/status", nil)
					r.Header.Set("Authorization", "Bearer "+os.Getenv("ADMIN"))
					w := httptest.NewRecorder()
					g.Handler(nil).ServeHTTP(w, r)
					if !strings.Contains(w.Body.String(), `"login":"login_required"`) {
						t.Fatal("account unavailable in admin status")
					}
					source.current.Store(&account.Snapshot{Login: account.Verified, CheckedAt: 20})
					wait(true, true)
					if reverse {
						stop()
						wait(false, false)
					}
				})
			}
		})
	}
}
