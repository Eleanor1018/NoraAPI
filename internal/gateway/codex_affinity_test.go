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

	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type codexDispatch struct {
	replica, scope string
	release        chan struct{}
}

// Observe the serialized worker request while holding its scheduler lease.
type codexTransport chan codexDispatch

func (calls codexTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	var req turn.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, err
	}
	call := codexDispatch{r.URL.Host, req.Scope, make(chan struct{})}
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
		calls := make(codexTransport, 5)
		route := backend.Route{Kind: scheduler.Runner, Provider: "codex", Protocol: backend.Responses, UpstreamModel: "m"}
		for _, id := range []string{"a", "b"} {
			client := worker.Client{URL: "http://" + id, Secret: os.Getenv("SECRET"), Transport: calls}
			if err := g.backends.Register(id, "s", "m", route, backend.Runner(client)); err != nil {
				t.Fatal(err)
			}
			g.pool.Extend(nil, []scheduler.Worker{{ID: id, Seat: "s", Model: "m", Kind: scheduler.Runner, Provider: "codex"}})
			g.pool.Observe(id, true)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		const hint = "private-thread"
		forged := strings.Repeat("f", 64)
		start := func(key, thread string) <-chan int {
			body := `{"model":"m","input":"hello","scope":"` + forged + `","prompt_cache_key":"not-a-session"}`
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
		next := func() codexDispatch {
			t.Helper()
			if len(calls) != 1 {
				t.Fatalf("expected one new dispatch, got %d", len(calls))
			}
			return <-calls
		}
		finish := func(d codexDispatch, done <-chan int) {
			t.Helper()
			close(d.release)
			if code := <-done; code != 200 {
				t.Fatalf("request returned %d", code)
			}
			synctest.Wait()
		}

		one := start("ONE", hint)
		first := next()
		queued := start("ONE", hint)
		if len(calls) != 0 || g.pool.Status().Queued != 1 {
			t.Fatal("same key and thread reached an idle replica concurrently")
		}
		two := start("TWO", hint)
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

		a := start("ONE", "")
		left := next()
		b := start("ONE", "")
		right := next()
		if left.replica == right.replica || left.scope != "" || right.scope != "" {
			t.Fatal("body fields established a session without a header")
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
		if page.Total != 5 || hits != 1 {
			t.Fatalf("completed=%d affinity=%d, want 5 and 1", page.Total, hits)
		}
	})
}
