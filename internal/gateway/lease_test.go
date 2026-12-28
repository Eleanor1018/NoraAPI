package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Real HTTP handlers and scheduler, with no outbound transport or wall timers.
func policyGateway(t *testing.T, execute backend.Execute) *Gateway {
	t.Helper()
	tokens(t)
	g, err := Load(strings.NewReader(bootstrap))
	if err != nil {
		t.Fatal(err)
	}
	if call(g.Handler(nil), "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":8}`).Code != 201 {
		t.Fatal("seat")
	}
	for _, id := range []string{"a", "b"} {
		route := backend.Route{Kind: scheduler.API, Protocol: backend.Responses, Provider: "test", UpstreamModel: id}
		if err := g.backends.Register(id, "s", id, route, backend.Endpoint{Execute: execute}); err != nil {
			t.Fatal(err)
		}
		g.pool.Extend(nil, []scheduler.Worker{{ID: id, Kind: scheduler.API, Seat: "s", Model: id, Capacity: 4}})
	}
	return g
}

func policyRequest(ctx context.Context, h http.Handler, key, model, hint string) int {
	r := httptest.NewRequestWithContext(ctx, "POST", "/v1/responses", strings.NewReader(fmt.Sprintf(`{"model":%q,"input":"hi","stream":true}`, model)))
	r.Header.Set("Authorization", "Bearer "+os.Getenv(key))
	r.Header.Set("Thread-Id", hint)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestKeyLeaseCoversStreamCancellationAndFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hits int
		g := policyGateway(t, func(w http.ResponseWriter, r *http.Request, b []byte, rec *telemetry.Record) error {
			hits++
			switch hits {
			case 1:
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {}\n\n")
				<-r.Context().Done()
				return r.Context().Err()
			case 2:
				return turn.ErrUpstreamInvalid
			}
			fmt.Fprint(w, `{"status":"completed"}`)
			return nil
		})
		h := g.Handler(nil)
		id := newKey(t, h, "ONE", `"max_concurrency":1`)
		newKey(t, h, "TWO", `"max_concurrency":1`)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan int, 1)
		go func() { done <- policyRequest(ctx, h, "ONE", "a", "thread") }()
		synctest.Wait()
		if g.pool.Status().Seats[0].Active != 1 {
			t.Fatal("missing stream lease")
		}
		blocked := make(chan int, 32)
		for range cap(blocked) {
			go func() { blocked <- policyRequest(t.Context(), h, "ONE", "b", "") }()
		}
		for range cap(blocked) {
			if <-blocked != 429 {
				t.Fatal("concurrency bypass")
			}
		}
		if policyRequest(t.Context(), h, "TWO", "a", "") != 400 || policyRequest(t.Context(), h, "TWO", "b", "") != 200 {
			t.Fatal("sibling affected or lease lost after upstream error")
		}
		cancel()
		if <-done != 200 || policyRequest(t.Context(), h, "ONE", "a", "") != 200 || hits != 4 {
			t.Fatal("lease not returned on stream abort")
		}
		page := requestLog(t, h, "?key_id="+id+"&outcome=rejected", os.Getenv("ONE"))
		if page.Total != cap(blocked) || page.Items[0].Reason != "key_concurrency" {
			t.Fatal("concurrency rejection attribution")
		}
	})
}

func TestRPMSharedAcrossModelsAndRefilled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := policyGateway(t, func(w http.ResponseWriter, r *http.Request, b []byte, rec *telemetry.Record) error {
			fmt.Fprint(w, `{"status":"completed"}`)
			return nil
		})
		h := g.Handler(nil)
		newKey(t, h, "ONE", `"rpm":1`)
		newKey(t, h, "TWO", `"rpm":1`)
		run := func(key, model string) int { return policyRequest(t.Context(), h, key, model, "") }
		if run("ONE", "missing") != 404 || run("ONE", "a") != 200 || run("ONE", "b") != 429 || run("TWO", "a") != 200 {
			t.Fatal("wrong RPM scope")
		}
		time.Sleep(59 * time.Second)
		if run("ONE", "b") != 429 || call(h, "GET", "/v1/models", "ONE", "").Code != 200 {
			t.Fatal("refilled early or discovery charged")
		}
		time.Sleep(time.Second)
		if run("ONE", "b") != 200 {
			t.Fatal("not refilled")
		}
	})
}

func TestProjectSessionIsolationAndQueueCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		g := policyGateway(t, func(w http.ResponseWriter, r *http.Request, b []byte, rec *telemetry.Record) error {
			<-release
			fmt.Fprint(w, `{"status":"completed"}`)
			return nil
		})
		h := g.Handler(nil)
		a, b := newProject(t, h, "项目一"), newProject(t, h, "项目二")
		for name, id := range map[string]string{"A": a, "A2": a, "B": b} {
			newKey(t, h, name, fmt.Sprintf(`"project":%q,"max_concurrency":1`, id))
		}
		start := func(ctx context.Context, key string) chan int {
			done := make(chan int, 1)
			go func() { done <- policyRequest(ctx, h, key, "a", "same") }()
			synctest.Wait()
			return done
		}
		first := start(t.Context(), "A")
		ctx, cancel := context.WithCancel(t.Context())
		same := start(ctx, "A2")
		other := start(t.Context(), "B")
		if s := g.pool.Status(); s.Queued != 1 || s.Seats[0].Active != 2 {
			t.Fatal("session isolation")
		}
		cancel()
		<-same
		if g.pool.Status().Queued != 0 {
			t.Fatal("wrong project queued")
		}
		close(release)
		if <-first != 200 || <-other != 200 || <-start(t.Context(), "A2") != 200 {
			t.Fatal("queue cancellation leaked capacity")
		}
		log := requestLog(t, h, "?outcome=completed")
		var affinity int
		for _, item := range log.Items {
			if item.Affinity {
				affinity++
			}
		}
		if len(log.Items) != 3 || affinity != 1 || !log.Items[0].Affinity {
			t.Fatal("cross-project affinity or missing shared affinity")
		}
	})
}

func TestEditPolicyWithQueuedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hits := 0
		g := policyGateway(t, func(w http.ResponseWriter, r *http.Request, b []byte, rec *telemetry.Record) error {
			hits++
			fmt.Fprint(w, `{"status":"completed"}`)
			return nil
		})
		h := g.Handler(nil)
		id := newKey(t, h, "ONE", `"models":["a"],"max_concurrency":1,"rpm":1`)
		update := func(body string, status int) {
			t.Helper()
			if got := call(h, "PUT", "/admin/api/keys/"+id, "ADMIN", body).Code; got != status {
				t.Fatalf("update %s returned %d, want %d", body, got, status)
			}
		}
		update(`{"seat":"another"}`, 400)
		update(`{"models":[]}`, 400)
		update(`{"rpm":-2}`, 400)
		done := make(chan int, 1)
		err := g.pool.Run(t.Context(), "s", "a", "thread", func(string) error {
			go func() { done <- policyRequest(t.Context(), h, "ONE", "a", "thread") }()
			synctest.Wait()
			if g.pool.Status().Queued != 1 {
				t.Fatal("missing queue entry")
			}
			update(`{"models":["b"],"rpm":2}`, 204)
			if policyRequest(t.Context(), h, "ONE", "b", "") != 429 {
				t.Fatal("edit reset usage")
			}
			return nil
		})
		if err != nil || <-done != 404 || hits != 0 {
			t.Fatal("old model reached backend")
		}
		if policyRequest(t.Context(), h, "ONE", "b", "") != 429 {
			t.Fatal("lost RPM balance")
		}
		time.Sleep(31 * time.Second)
		if policyRequest(t.Context(), h, "ONE", "b", "") != 200 {
			t.Fatal("did not release edited key")
		}
		update(`{"all_models":true,"rpm":0}`, 204)
		if policyRequest(t.Context(), h, "ONE", "a", "") != 200 {
			t.Fatal("seat permissions not restored")
		}
		if call(h, "DELETE", "/admin/api/keys/"+id, "ADMIN", "").Code != 204 {
			t.Fatal("revoke")
		}
		update(`{"all_models":true}`, 409)
	})
}

func TestTightenLimitsWhileWaiting(t *testing.T) {
	for _, change := range []string{`{"max_concurrency":1}`, `{"rpm":1}`} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := policyGateway(t, func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error {
					t.Error("stale admission reached backend")
					return nil
				})
				h := g.Handler(nil)
				id := newKey(t, h, "ONE", `"models":["a"]`)
				done := make(chan int, 1)
				err := g.pool.Run(t.Context(), "s", "a", "thread", func(string) error {
					go func() { done <- policyRequest(t.Context(), h, "ONE", "a", "thread") }()
					synctest.Wait()
					if g.pool.Status().Queued != 1 {
						t.Fatal("not queued")
					}
					if call(h, "PUT", "/admin/api/keys/"+id, "ADMIN", change).Code != 204 {
						t.Fatal("limit update")
					}
					return nil
				})
				if err != nil || <-done != 429 {
					t.Fatal("stale limits")
				}
				log := requestLog(t, h, "?key_id="+id)
				if len(log.Items) != 1 || log.Items[0].Backend != "" || log.Items[0].Outcome != telemetry.Rejected || g.pool.Status().Failed != 0 {
					t.Fatal("policy denial attributed to backend")
				}
			})
		})
	}
}

func TestDispatchRejectsReplacedRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reject := func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error {
			t.Error("stale route dispatched")
			return nil
		}
		g := policyGateway(t, reject)
		h := g.Handler(nil)
		newKey(t, h, "ONE", `"models":["a"]`)
		done := make(chan int, 1)
		err := g.pool.Run(t.Context(), "s", "a", "thread", func(string) error {
			go func() { done <- policyRequest(t.Context(), h, "ONE", "a", "thread") }()
			synctest.Wait()
			if g.pool.Status().Queued != 1 {
				t.Fatal("not queued")
			}
			next := backend.NewRegistry()
			route := backend.Route{Kind: scheduler.API, Protocol: backend.Responses, Provider: "test", UpstreamModel: "replacement"}
			if err := next.Register("a", "s", "a", route, backend.Endpoint{Execute: reject}); err != nil {
				t.Fatal(err)
			}
			g.mu.Lock()
			g.backends = next
			g.mu.Unlock()
			return nil
		})
		if err != nil || <-done != 404 {
			t.Fatal("old body accepted on new route")
		}
	})
}

func TestNewReplicaCanServeQueuedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := policyGateway(t, func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error {
			t.Error("unexpected original target")
			return nil
		})
		h := g.Handler(nil)
		newKey(t, h, "ONE", `"models":["a"],"rpm":1`)
		done := make(chan int, 1)
		err := g.pool.Run(t.Context(), "s", "a", "thread", func(string) error {
			go func() { done <- policyRequest(t.Context(), h, "ONE", "a", "thread") }()
			synctest.Wait()
			if g.pool.Status().Queued != 1 {
				t.Fatal("not queued")
			}
			g.mu.Lock()
			defer g.mu.Unlock()
			next := g.backends.Clone()
			route := backend.Route{Kind: scheduler.API, Protocol: backend.Responses, Provider: "test", UpstreamModel: "new-upstream"}
			execute := func(w http.ResponseWriter, _ *http.Request, b []byte, _ *telemetry.Record) error {
				if !strings.Contains(string(b), `"model":"new-upstream"`) {
					t.Error("wrong replica model")
				}
				w.WriteHeader(200)
				return nil
			}
			if err := next.Register("extra", "s", "a", route, backend.Endpoint{Execute: execute}); err != nil {
				t.Fatal(err)
			}
			g.backends = next
			g.pool.Extend(nil, []scheduler.Worker{{ID: "extra", Kind: scheduler.API, Seat: "s", Model: "a", Capacity: 1}})
			g.pool.Drain("a", true)
			return nil
		})
		if err != nil || <-done != 200 {
			t.Fatal("new replica rejected an authorized request")
		}
		if policyRequest(t.Context(), h, "ONE", "a", "") != 429 {
			t.Fatal("lost key rate limit")
		}
	})
}

func TestRevokedQueueEntryDoesNotSpendChannelRPM(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hits int
		g := policyGateway(t, func(w http.ResponseWriter, _ *http.Request, _ []byte, _ *telemetry.Record) error {
			hits++
			fmt.Fprint(w, `{"status":"completed"}`)
			return nil
		})
		g.pool.ReplaceAPI(scheduler.Worker{ID: "a", Kind: scheduler.API, Seat: "s", Model: "a", Capacity: 1, RPM: 1}, false)
		h := g.Handler(nil)
		id := newKey(t, h, "ONE", `"models":["a"]`)
		newKey(t, h, "TWO", `"models":["a"]`)
		done := make(chan int, 1)
		err := g.pool.Run(t.Context(), "s", "a", "", func(string) error {
			time.Sleep(time.Minute) // Refill the bucket while the only slot is occupied.
			go func() { done <- policyRequest(t.Context(), h, "ONE", "a", "") }()
			synctest.Wait()
			if g.pool.Status().Queued != 1 || call(h, "DELETE", "/admin/api/keys/"+id, "ADMIN", "").Code != 204 {
				t.Fatal("could not revoke queued key")
			}
			return nil
		})
		if err != nil || <-done != 401 || hits != 0 {
			t.Fatal("revoked request was not rejected")
		}
		if code := policyRequest(t.Context(), h, "TWO", "a", ""); code != 200 {
			t.Fatalf("valid sibling lost shared RPM to a revoked key: %d", code)
		}
		if policyRequest(t.Context(), h, "TWO", "a", "") != 429 || hits != 1 {
			t.Fatal("channel budget was not charged exactly once")
		}
	})
}

func TestDrainBetweenLeaseAndDispatch(t *testing.T) {
	g := policyGateway(t, func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error {
		t.Fatal("draining target executed")
		return nil
	})
	newKey(t, g.Handler(nil), "ONE", `"models":["a"]`)
	digest := auth.Key(os.Getenv("ONE"))
	a, reason := g.admit(digest, "a", backend.Responses, map[string]json.RawMessage{}, false)
	if reason != "" {
		t.Fatal(reason)
	}
	defer g.releaseKey(a.key)
	err := g.pool.Run(t.Context(), "s", "a", "", func(id string) error {
		g.pool.Drain(id, true)
		if target, reason := g.dispatchTarget(a, digest, "a", backend.Responses, id); target != nil || reason != "model_unavailable" {
			t.Fatal("drained target remained available", reason)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
