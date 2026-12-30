package gateway

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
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

// Cut a real SSE stream after a visible delta. Only a subsequent client turn
// may use the other replica. A client disconnect must leave its tunnel alive.
func TestReverseFleetInterruption(t *testing.T) {
	for _, fault := range []string{"runner", "client"} {
		t.Run(fault, func(t *testing.T) {
			var calls atomic.Int32
			stopped := make(chan struct{}, 2)
			f := newFleet(t, func(id string) fleetRunner {
				return func(ctx context.Context, r turn.Request, emit turn.Emit) error {
					calls.Add(1)
					if err := emit(turn.Event{Delta: id}); err != nil {
						return err
					}
					if r.Instructions == "hold" {
						<-ctx.Done()
						stopped <- struct{}{}
						return ctx.Err()
					}
					return nil
				}
			})
			req, err := http.NewRequestWithContext(f.ctx, "POST", f.server.URL+"/v1/responses",
				strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"private-input","instructions":"hold"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+os.Getenv("LAPTOP"))
			req.Header.Set("Thread-Id", fleetThread)
			res, err := f.server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			lines := bufio.NewScanner(res.Body)
			var id string
			for lines.Scan() {
				line, ok := strings.CutPrefix(lines.Text(), "data: ")
				var event struct{ Type, Delta string }
				if ok && json.Unmarshal([]byte(line), &event) == nil && event.Type == "response.output_text.delta" {
					id = event.Delta
					break
				}
			}
			if f.stop[id] == nil {
				t.Fatal("no visible delta before interruption")
			}
			if fault == "runner" {
				f.stop[id]()
				var failed bool
				for lines.Scan() {
					if strings.Contains(lines.Text(), "response.completed") {
						t.Fatal("lost runner reported success")
					}
					failed = failed || strings.Contains(lines.Text(), "response.failed")
				}
				if !failed || lines.Err() != nil {
					t.Fatal("missing terminal failure")
				}
			} else {
				res.Body.Close()
			}
			select {
			case <-stopped:
			case <-f.ctx.Done():
				t.Fatal("runner never released interrupted command")
			}
			f.wait(t, func(s scheduler.Status) bool {
				for _, w := range s.Workers {
					if w.ID == id {
						return w.Online == (fault == "client") && s.Seats[0].Active == 0
					}
				}
				return false
			})
			out := <-f.start(f.ctx, "LAPTOP", fleetThread, "next")
			if out.Code != 200 || !strings.Contains(out.Body.String(), "response.completed") || calls.Load() != 2 {
				t.Fatalf("follow-up failed or replayed, invocations=%d", calls.Load())
			}
			f.checkIdle(t)
			h := f.server.Config.Handler
			f.wait(t, func(s scheduler.Status) bool { return requestLog(t, h, "").Total >= 2 })
			p := requestLog(t, h, "", fleetThread, "private-input")
			if p.Total != 2 || p.Summary.Completed != 1 {
				t.Fatal("expected one success for two turns")
			}
			for _, r := range p.Items {
				if r.Outcome != telemetry.Completed {
					continue
				}
				if fault == "runner" && (r.Backend == id || r.AffinityMiss != "offline" || p.Summary.Failed != 1) {
					t.Fatal("follow-up did not move off the disconnected runner")
				}
				if fault == "client" && (r.Backend != id || !r.Affinity || p.Summary.Cancelled != 1) {
					t.Fatal("client cancellation damaged a healthy binding")
				}
			}
		})
	}
}

// Two long turns occupy both replicas. Transfer the queued work to one
// replica while it is busy, and reconcile the dashboard with request detail.
// Cache counts are synthetic and deliberately absent for one in three turns.
func TestReverseFleetMixedLoad(t *testing.T) {
	const turns = 24
	release := make(chan struct{})
	var calls atomic.Int32
	f := newFleet(t, func(id string) fleetRunner {
		return func(ctx context.Context, r turn.Request, emit turn.Emit) error {
			n := calls.Add(1)
			if n <= 2 {
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if n%3 != 0 {
				in, cached := int64(10), int64(4)
				if err := emit(turn.Event{Usage: &telemetry.Usage{Input: &in, Cached: &cached}}); err != nil {
					return err
				}
			}
			return emit(turn.Event{Delta: id})
		}
	})
	pending := make([]<-chan *httptest.ResponseRecorder, 0, turns)
	for i := range turns {
		key := "LAPTOP"
		if i%2 == 1 {
			key = "DESKTOP"
		}
		pending = append(pending, f.start(f.ctx, key, fleetThread, "load"))
	}
	f.wait(t, func(s scheduler.Status) bool {
		return calls.Load() == 2 && s.Queued == turns-2 && s.Seats[0].Active == 2
	})
	f.setDrain(t, "east", true)
	close(release)
	for _, done := range pending {
		if r := <-done; r.Code != 200 || !strings.Contains(r.Body.String(), "response.completed") {
			t.Fatal("missing terminal success")
		}
	}
	f.checkIdle(t)
	h := f.server.Config.Handler
	m := readMetrics(t, h, "", fleetThread, "private-input")
	page := requestLog(t, h, "?limit=50", fleetThread, "private-input")
	if m.Dispatched != turns || m.Summary.Completed != turns || len(page.Items) != turns || calls.Load() != turns {
		t.Fatal("lost, duplicated or replayed request")
	}
	var hits, transfers int
	var times []int64
	perKey := map[string]int{}
	for _, r := range page.Items {
		perKey[r.KeyID]++
		times = append(times, r.QueueMS)
		if r.Affinity {
			hits++
		}
		if r.AffinityMiss != "" {
			transfers++
			if r.AffinityMiss != "draining" || r.Backend != "west" {
				t.Fatal("unexpected reassignment")
			}
		}
	}
	slices.Sort(times)
	p95 := times[(95*turns+99)/100-1]
	if m.Queue.Samples != turns || m.Queue.P95MS == nil || *m.Queue.P95MS != p95 ||
		hits != turns-3 || hits != m.AffinityHits || transfers != 1 ||
		perKey[f.keys["LAPTOP"]] != turns/2 || perKey[f.keys["DESKTOP"]] != turns/2 {
		t.Fatalf("mixed load accounting: hits=%d transfers=%d queue samples=%d", hits, transfers, m.Queue.Samples)
	}
	if m.Summary.CacheSamples != 16 || m.Summary.CacheHitRatio == nil || *m.Summary.CacheHitRatio != 0.4 {
		t.Fatal("missing counts were treated as zero or reported cache usage was lost")
	}
	t.Logf("loopback: dispatched=%d queue_p95_ms=%d affinity_hits=%d reassignments=%d/%d synthetic_cache_samples=%d/%d",
		m.Dispatched, p95, hits, transfers, hits+transfers, m.Summary.CacheSamples, m.Dispatched)
}
