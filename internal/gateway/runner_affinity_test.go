package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type runnerDispatch struct {
	replica, scope string
	release        chan struct{}
}

// Observe the serialized worker request while holding its scheduler lease.
type runnerTransport chan runnerDispatch

func (calls runnerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	var req turn.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, err
	}
	call := runnerDispatch{r.URL.Host, req.Scope, make(chan struct{})}
	calls <- call
	select {
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-call.release:
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"event":{"delta":"ok"}}
{"end":"ok"}
`))}, nil
}

func TestCodexRunnerSessionAffinity(t *testing.T) {
	testRunnerSessionAffinity(t, "codex")
}

func TestAntigravityRunnerSessionAffinity(t *testing.T) {
	testRunnerSessionAffinity(t, "antigravity")
}

func testRunnerSessionAffinity(t *testing.T, provider string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		tokens(t)
		g, err := Load(strings.NewReader(bootstrap))
		if err != nil {
			t.Fatal(err)
		}
		h := g.Handler(nil)
		if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
			t.Fatal("create seat")
		}
		project := `"project":"` + newProject(t, h, "shared") + `"`
		firstKey := newKey(t, h, "ONE", project)
		newKey(t, h, "TWO", project)
		calls := make(runnerTransport, 5)
		listed := true
		for _, replica := range []struct{ id, model string }{{"a", "m"}, {"b", "m"}, {"c", "n"}} {
			id, model := replica.id, replica.model
			route := backend.Route{Kind: scheduler.Runner, Provider: provider, Protocol: backend.Responses, UpstreamModel: model, AuthMode: account.Subscription}
			identity := worker.Identity{ID: id, Seat: "s", Model: model, Provider: provider, AuthMode: account.Subscription}
			client := worker.Client{Identity: identity, URL: "http://" + id, Secret: os.Getenv("SECRET"), Transport: calls}
			if err := g.backends.Register(id, "s", model, route, backend.Runner(client)); err != nil {
				t.Fatal(err)
			}
			g.pool.Extend(nil, []scheduler.Worker{{ID: id, Seat: "s", Model: model, Kind: scheduler.Runner, Provider: provider}})
			g.pool.ObserveRunner(id, &account.Snapshot{Login: account.Verified, Listed: &listed, CheckedAt: 1}, true)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		const hint = "private-thread"
		forged := strings.Repeat("f", 64)
		start := func(key, model, thread string) <-chan int {
			body := `{"model":"` + model + `","input":"hello","scope":"` + forged + `","prompt_cache_key":"not-a-session"}`
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+os.Getenv(key))
			if thread != "" {
				r.Header.Set("Thread-Id", thread)
				r.Header.Set("Session-Id", thread)
			}
			done := make(chan int, 1)
			go func() {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				done <- w.Code
			}()
			synctest.Wait()
			return done
		}
		next := func() runnerDispatch {
			t.Helper()
			if len(calls) != 1 {
				t.Fatalf("expected one new dispatch, got %d", len(calls))
			}
			return <-calls
		}
		finish := func(d runnerDispatch, done <-chan int) {
			t.Helper()
			close(d.release)
			if code := <-done; code != 200 {
				t.Fatalf("request returned %d", code)
			}
			synctest.Wait()
		}

		one := start("ONE", "m", hint)
		first := next()
		digest := auth.Key(os.Getenv("ONE"))
		if first.scope != runnerScope(digest, g.keys[digest], backend.Responses, "m", hint) {
			t.Fatal("dispatch did not bind the key, protocol, model and thread to the worker scope")
		}
		queued := start("ONE", "m", hint)
		if len(calls) != 0 || g.pool.Status().Queued != 1 {
			t.Fatal("same key and thread reached an idle replica concurrently")
		}
		two := start("TWO", "m", hint)
		other := next()
		if first.replica == other.replica || first.scope == other.scope ||
			len(first.scope) != 64 || len(other.scope) != 64 || first.scope == forged || other.scope == forged {
			t.Fatal("sibling keys did not receive independent gateway scopes")
		}
		finish(other, two)
		finish(first, one)
		resumed := next()
		if resumed.replica != first.replica || resumed.scope != first.scope {
			t.Fatal("queued turn lost its original replica or scope")
		}
		finish(resumed, queued)

		for _, tc := range []struct{ model, thread string }{{"n", hint}, {"m", "another-thread"}} {
			done := start("ONE", tc.model, tc.thread)
			d := next()
			if d.scope == first.scope || d.scope != runnerScope(digest, g.keys[digest], backend.Responses, tc.model, tc.thread) {
				t.Fatal("different model or thread reused a scope")
			}
			finish(d, done)
		}

		a := start("ONE", "m", "")
		left := next()
		b := start("ONE", "m", strings.Repeat("x", 129))
		right := next()
		if left.replica == right.replica || left.scope != "" || right.scope != "" {
			t.Fatal("body fields or a truncated header established a session")
		}
		finish(left, a)
		finish(right, b)
		page := requestLog(t, h, "?outcome=completed", hint, forged, first.scope, other.scope)
		hits := 0
		for _, item := range page.Items {
			if item.Affinity {
				if item.KeyID != firstKey || item.Backend != first.replica {
					t.Fatal("affinity credited to the wrong key or replica")
				}
				hits++
			}
		}
		if page.Total != 7 || hits != 1 {
			t.Fatalf("completed=%d affinity=%d, want 7 and 1", page.Total, hits)
		}
	})
}
