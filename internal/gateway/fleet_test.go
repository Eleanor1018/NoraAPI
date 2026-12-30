package gateway

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

const fleetThread = "same-private-thread"

type fleetRunner func(context.Context, turn.Request, turn.Emit) error

func (run fleetRunner) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	return run(ctx, req, emit)
}

func (fleetRunner) AccountStatus() *account.Snapshot {
	return &account.Snapshot{Login: account.Verified, CheckedAt: time.Now().Unix()}
}

// Only the CLI is synthetic. Each replica has its own authenticated reverse
// connection and worker concurrency gate. Neither gets a platform key.
type fleet struct {
	g      *Gateway
	server *httptest.Server
	ctx    context.Context
	stop   map[string]context.CancelFunc
	keys   map[string]string
}

func newFleet(t *testing.T, run func(string) fleetRunner) *fleet {
	t.Helper()
	tokens(t)
	g, err := Load(strings.NewReader(`{"admin_env":"ADMIN","wait_seconds":10,"queue_limit":32,"seats":[{"id":"s","capacity":2,"key_env":"KEY"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	f := &fleet{g: g, server: server, ctx: ctx, stop: map[string]context.CancelFunc{}, keys: map[string]string{}}
	for _, id := range []string{"east", "west"} {
		key := rand.Text() + rand.Text()
		body := fmt.Sprintf(`{"id":%q,"seat":"s","model":"gpt-5.4","kind":"runner","provider":"codex","protocol":"responses","connection":"reverse","secret":%q}`, id, key)
		if res := call(h, "POST", "/admin/api/backends", "ADMIN", body); res.Code != 201 {
			t.Fatal("register", id, res.Code)
		}
		identity := worker.Identity{ID: id, Seat: "s", Model: "gpt-5.4"}
		task, stop := context.WithCancel(ctx)
		f.stop[id] = stop
		go tunnel.Connect(task, server.URL, id, key, worker.Handler(identity, key, run(id)))
	}
	f.wait(t, func(s scheduler.Status) bool {
		return len(s.Workers) == 2 && s.Workers[0].Healthy && s.Workers[1].Healthy
	})
	for _, name := range []string{"LAPTOP", "DESKTOP"} {
		f.keys[name] = newKey(t, h, name, `"project":"`+newProject(t, h, name)+`","models":["gpt-5.4"]`)
	}
	return f
}

func (f *fleet) wait(t *testing.T, ready func(scheduler.Status) bool) {
	t.Helper()
	for {
		s := f.g.pool.Status()
		if ready(s) {
			return
		}
		select {
		case <-f.ctx.Done():
			t.Fatalf("fleet timeout: active=%d queued=%d", s.Seats[0].Active, s.Queued)
		case <-time.After(time.Millisecond):
		}
	}
}

func (f *fleet) start(ctx context.Context, key, thread, tag string) <-chan *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"model":"gpt-5.4","stream":true,"input":"private-input","instructions":%q}`, tag)
	r := httptest.NewRequestWithContext(ctx, "POST", "/v1/responses", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+os.Getenv(key))
	r.Header.Set("Thread-Id", thread)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		f.server.Config.Handler.ServeHTTP(w, r)
		done <- w
	}()
	return done
}

func (f *fleet) setDrain(t *testing.T, id string, value bool) {
	t.Helper()
	res := call(f.server.Config.Handler, "PUT", "/admin/api/workers/"+id+"/drain", "ADMIN", fmt.Sprintf(`{"draining":%t}`, value))
	if res.Code != 204 {
		t.Fatal("drain", id, res.Code)
	}
}

func (f *fleet) checkIdle(t *testing.T) {
	t.Helper()
	s := f.g.pool.Status()
	if s.Queued != 0 || s.Seats[0].Active != 0 || s.Workers[0].Active != 0 || s.Workers[1].Active != 0 {
		t.Fatalf("leaked capacity: active=%d queued=%d", s.Seats[0].Active, s.Queued)
	}
}

func TestReverseFleetDrainAndRevocation(t *testing.T) {
	type admission struct{ id, scope string }
	started := make(chan admission, 6)
	release := map[string]chan struct{}{"a": make(chan struct{}), "b": make(chan struct{})}
	f := newFleet(t, func(id string) fleetRunner {
		return func(ctx context.Context, r turn.Request, emit turn.Emit) error {
			started <- admission{id, r.Scope}
			if ch := release[r.Instructions]; ch != nil {
				select {
				case <-ch:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return emit(turn.Event{Delta: "ok"})
		}
	})
	next := func() admission {
		t.Helper()
		select {
		case got := <-started:
			return got
		case <-f.ctx.Done():
			t.Fatal("missing dispatch")
			return admission{}
		}
	}
	a := f.start(f.ctx, "LAPTOP", fleetThread, "a")
	first := next()
	b := f.start(f.ctx, "DESKTOP", fleetThread, "b")
	second := next()
	if first.id == second.id || first.scope == "" || second.scope == "" || first.scope == second.scope {
		t.Fatal("two independent projects failed to occupy isolated replicas")
	}
	queued := f.start(f.ctx, "LAPTOP", fleetThread, "follow")
	withdrawn := f.start(f.ctx, "DESKTOP", fleetThread, "withdrawn")
	f.wait(t, func(s scheduler.Status) bool { return s.Seats[0].Active == 2 && s.Queued == 2 })
	f.setDrain(t, first.id, true)
	h := f.server.Config.Handler
	if call(h, "DELETE", "/admin/api/keys/"+f.keys["DESKTOP"], "ADMIN", "").Code != 204 {
		t.Fatal("revoke")
	}
	close(release["b"])
	if (<-b).Code != 200 || (<-withdrawn).Code != 401 {
		t.Fatal("revocation changed an active stream or let queued work through")
	}
	// A spare replica cannot take the next turn of a still-active session.
	if s := f.g.pool.Status(); s.Seats[0].Active != 1 || s.Queued != 1 {
		t.Fatal("session serialization lost")
	}
	close(release["a"])
	if (<-a).Code != 200 || (<-queued).Code != 200 {
		t.Fatal("drain interrupted existing work or lost the pending request")
	}
	if got := next(); got.id != second.id || got.scope != first.scope || len(started) != 0 {
		t.Fatal("wrong failover scope, replay or revoked dispatch")
	}
	f.checkIdle(t)
	page := requestLog(t, h, "", fleetThread, first.scope, second.scope, "private-input")
	if page.Total != 4 || page.Summary.Completed != 3 || page.Summary.Rejected != 1 {
		t.Fatal("missing request accounting")
	}
	for _, r := range page.Items {
		if r.Backend == second.id && r.KeyID == f.keys["LAPTOP"] && r.AffinityMiss == "draining" {
			return
		}
	}
	t.Fatal("missing drain attribution on reassignment")
}
