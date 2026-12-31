package scheduler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func pool(n int) *Pool {
	p := New([]Seat{{ID: "a", Capacity: n}, {ID: "b", Capacity: 1}}, []Worker{
		{ID: "a1", Seat: "a", Model: "m"}, {ID: "a2", Seat: "a", Model: "m"}, {ID: "b1", Seat: "b", Model: "m"},
	}, 1, time.Second)
	for _, id := range []string{"a1", "a2", "b1"} {
		p.Observe(id, true)
	}
	return p
}
func accept(string) error { return nil }
func TestRouting(t *testing.T) {
	p := pool(1)
	run := func(seat, session, want string) {
		t.Helper()
		err := p.Run(t.Context(), seat, "m", session, func(id string) error {
			if id != want {
				t.Fatalf("got %s, want %s", id, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	run("a", "chat", "a1")
	run("a", "chat", "a1")
	run("b", "chat", "b1")
	run("a", "", "a2")
	p.Drain("a1", true)
	run("a", "chat", "a2")
	p.Observe("a2", false)
	if err := p.Run(t.Context(), "a", "m", "", accept); err != turn.ErrUnavailable {
		t.Fatal(err)
	}
	if err := p.Run(t.Context(), "b", "other", "", accept); err != turn.ErrModel {
		t.Fatal(err)
	}
}
func TestSeatPause(t *testing.T) {
	p := pool(2)
	_ = p.Run(t.Context(), "a", "m", "", func(string) error { return turn.ErrQuota })
	if err := p.Run(t.Context(), "a", "m", "", accept); err != turn.ErrBusy {
		t.Fatal(err)
	}
	if !p.SetPaused("a", "", false) {
		t.Fatal("missing seat")
	}
	if err := p.Run(t.Context(), "a", "m", "", accept); err != nil {
		t.Fatal(err)
	}
}
func TestWaitAndCancel(t *testing.T) {
	for _, capacity := range []int{1, 2} {
		p := pool(capacity)
		ctx, cancel := context.WithCancel(t.Context())
		err := p.Run(ctx, "a", "m", "thread", func(string) error {
			done := make(chan error, 1)
			second := "thread"
			if capacity == 1 {
				second = "other"
			}
			go func() { done <- p.Run(ctx, "a", "m", second, accept) }()
			for deadline := time.Now().Add(time.Second); p.Status().Queued != 1; {
				if time.Now().After(deadline) {
					t.Fatal("no waiter")
				}
				time.Sleep(time.Millisecond)
			}
			if err := p.Run(ctx, "a", "m", "thread", accept); err != turn.ErrBusy {
				t.Fatal(err)
			}
			if err := p.Run(ctx, "b", "m", "thread", accept); err != nil {
				t.Fatal(err)
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			return nil
		})
		cancel()
		if err != nil || p.Status().Queued != 0 || p.Status().Seats[0].Active != 0 {
			t.Fatal("leaked admission", err)
		}
	}
}
func TestContention(t *testing.T) {
	p := pool(1)
	p.limit = 1024
	var calls atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		wg.Go(func() {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if i%3 == 0 {
				time.AfterFunc(10*time.Microsecond, cancel)
			}
			err := p.Run(ctx, "a", "m", "", func(string) error {
				if calls.Add(1) > 1 {
					t.Error("over capacity")
				}
				calls.Add(-1)
				return nil
			})
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if s := p.Status(); s.Seats[0].Active != 0 || s.Queued != 0 || s.Completed == 0 {
		t.Fatal(s)
	}
}
func BenchmarkAdmission(b *testing.B) {
	p := pool(2)
	for b.Loop() {
		_ = p.Run(b.Context(), "a", "m", "s", accept)
	}
}

func TestTurnFailureDoesNotChangeHealth(t *testing.T) {
	p := pool(1)
	_ = p.Run(t.Context(), "a", "m", "chat", func(string) error { return turn.ErrUnavailable })
	if !p.Status().Workers[0].Healthy {
		t.Fatal("only probes can change health")
	}
	p.wait = time.Millisecond
	err := p.Run(t.Context(), "a", "m", "", func(string) error {
		return p.Run(t.Context(), "a", "m", "", accept)
	})
	if err != turn.ErrBusy || p.Status().Queued != 0 {
		t.Fatal("timeout leaked ticket", err)
	}
}

func TestBackendCapacityAndQuota(t *testing.T) {
	p := New([]Seat{{ID: "a", Capacity: 4}}, []Worker{
		{ID: "api", Kind: API, Seat: "a", Model: "paid", Capacity: 2},
		{ID: "cli", Kind: Runner, Seat: "a", Model: "included", Capacity: 12},
	}, 0, time.Second)
	p.Observe("cli", true)
	run := func(model, session string, f func(string) error) error {
		return p.Run(t.Context(), "a", model, session, f)
	}
	if err := run("included", "1", func(string) error {
		if run("included", "2", accept) != turn.ErrBusy {
			t.Fatal("runner accepted concurrent turn")
		}
		return turn.ErrQuota
	}); err != turn.ErrQuota {
		t.Fatal(err)
	}
	if run("included", "3", accept) != turn.ErrBusy {
		t.Fatal("subscription not paused")
	}
	err := run("paid", "a", func(string) error {
		if run("paid", "a", accept) != turn.ErrBusy {
			t.Fatal("thread ran concurrently")
		}
		return run("paid", "b", func(string) error {
			if run("paid", "c", accept) != turn.ErrBusy {
				t.Fatal("api over capacity")
			}
			if w := p.Status().Workers[0]; w.Active != 2 || !w.Busy || w.Capacity != 2 {
				t.Fatal(w)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("subscription quota affected API: %v", err)
	}
	if w := p.Status().Workers[0]; w.Active != 0 || w.Busy || w.LastSeen == nil {
		t.Fatal(w)
	}
}

func TestIndependentRateLimits(t *testing.T) {
	p := New([]Seat{{ID: "a", Capacity: 3}}, []Worker{
		{ID: "first", Seat: "a", Kind: API, Model: "m", Capacity: 2, RPM: 1},
		{ID: "second", Seat: "a", Kind: API, Model: "m", Capacity: 2, RPM: 1},
	}, 10, time.Minute)
	for _, want := range []string{"first", "second"} {
		if err := p.Run(t.Context(), "a", "m", "same", func(id string) error {
			if id != want {
				t.Fatalf("got %s, want %s", id, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Run(t.Context(), "a", "m", "", accept); err != turn.ErrBusy {
		t.Fatal(err)
	}
}

func TestPendingNotRoutable(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{
		{ID: "new", Seat: "s", Model: "m", Kind: API, Pending: true},
	}, 0, time.Second)
	if p.Enabled("new") || len(p.Models("s")) > 0 || p.Run(t.Context(), "s", "m", "", accept) != turn.ErrModel {
		t.Fatal("pending model exposed")
	}
	if p.Activate("other") || !p.Activate("new") || !p.Activate("new") || len(p.routes[route{"s", "m"}]) != 1 {
		t.Fatal("bad activation")
	}
	if !p.Enabled("new") || len(p.Models("s")) != 1 || len(p.Models("other")) != 0 || p.Run(t.Context(), "s", "m", "", accept) != nil {
		t.Fatal("route not available")
	}
}

// A throttled replica must not prevent waiting for another in-flight slot.
func TestRateLimitAndSaturation(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 2}}, []Worker{
		{ID: "limited", Seat: "s", Model: "m", Kind: API, RPM: 1},
		{ID: "free", Seat: "s", Model: "m", Kind: API},
	}, 2, time.Second)
	if err := p.Run(t.Context(), "s", "m", "", accept); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	err := p.Run(t.Context(), "s", "m", "", func(id string) error {
		if id != "free" {
			t.Fatal(id)
		}
		go func() { done <- p.Run(t.Context(), "s", "m", "", accept) }()
		for deadline := time.Now().Add(time.Second); p.Status().Queued < 1; {
			select {
			case err := <-done:
				t.Fatalf("rejected: %v", err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("never queued")
			}
			time.Sleep(time.Millisecond)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAPICooldowns(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 2}}, []Worker{
		{ID: "a", Seat: "s", Model: "a", Kind: API}, {ID: "b", Seat: "s", Model: "b", Kind: API},
	}, 0, time.Second)
	run := func(model string, err error) error {
		return p.Run(t.Context(), "s", model, "", func(string) error { return err })
	}
	for range 2 {
		_ = run("a", turn.ErrUnavailable)
	}
	_ = run("a", turn.ErrInvalid)
	if !p.Status().Workers[0].Healthy {
		t.Fatal("invalid input penalized upstream")
	}
	_ = run("a", turn.ErrUnavailable)
	if run("a", nil) != turn.ErrUnavailable || p.Status().Workers[0].Healthy || run("b", nil) != nil {
		t.Fatal("cooldown not scoped to endpoint")
	}
	p.workers["a"].unavailableUntil = time.Now().Add(-time.Second)
	if run("a", nil) != nil {
		t.Fatal("endpoint failed to recover")
	}
	_ = run("a", &turn.RateLimit{After: time.Minute})
	if run("a", nil) != turn.ErrBusy || run("b", nil) != nil || p.Status().Workers[0].Healthy {
		t.Fatal("throttled endpoint selected")
	}
}

func TestQueuedRequestSurvivesProbeMiss(t *testing.T) {
	p := pool(1)
	done := make(chan error, 1)
	err := p.Run(t.Context(), "b", "m", "first", func(id string) error {
		go func() { done <- p.Run(t.Context(), "b", "m", "next", accept) }()
		for deadline := time.Now().Add(time.Second); p.Status().Queued != 1; {
			if time.Now().After(deadline) {
				t.Fatal("never queued")
			}
			time.Sleep(time.Millisecond)
		}
		p.Observe(id, false)
		if p.Status().Queued != 1 || p.Run(t.Context(), "b", "m", "new", accept) != turn.ErrUnavailable {
			t.Fatal("lost queue or admitted during outage")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p.Observe("b1", true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestExtendWhileOccupied(t *testing.T) {
	p := pool(1)
	if err := p.Run(t.Context(), "a", "m", "session", func(string) error {
		p.Extend([]Seat{{ID: "other", Capacity: 2}}, []Worker{{ID: "api", Seat: "other", Model: "m", Kind: API, Capacity: 2}})
		if p.Status().Seats[0].Active != 1 {
			t.Fatal("lost existing lease")
		}
		return p.Run(t.Context(), "other", "m", "session", accept)
	}); err != nil {
		t.Fatal(err)
	}
	if s := p.Status(); s.Completed != 2 || s.Seats[0].Active != 0 {
		t.Fatal("lost stats")
	}
}

func TestObservedLease(t *testing.T) {
	p := pool(1)
	p.wait = 8 * time.Millisecond
	r := &telemetry.Record{Outcome: telemetry.Incomplete}
	if err := p.RunObserved(t.Context(), "a", "m", "s", r, func(id string) error {
		if r.Candidates != 2 || r.Affinity || id != r.Backend {
			t.Fatalf("decision %+v", r)
		}
		var queued telemetry.Record
		if err := p.RunObserved(t.Context(), "a", "m", "s", &queued, accept); err != turn.ErrBusy || queued.Reason != "queue_timeout" || queued.QueueMS < 1 || queued.Backend != "" {
			t.Fatalf("queue %+v: %v", queued, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	second := &telemetry.Record{Outcome: telemetry.Completed}
	if err := p.RunObserved(t.Context(), "a", "m", "s", second, accept); err != nil || !second.Affinity || second.Backend != r.Backend {
		t.Fatalf("reused %+v: %v", second, err)
	}
	if err := p.RunObserved(t.Context(), "a", "m", "s", nil, accept); err != nil {
		t.Fatal(err)
	}
	for _, w := range p.Status().Workers {
		if w.ID == r.Backend && (w.Completed != 1 || w.Failed != 1 || w.Active != 0) {
			t.Fatalf("lease %+v", w)
		}
	}
}

func TestRejectedReservationDoesNotBindAffinity(t *testing.T) {
	p := pool(2)
	reject := func(string) error { return turn.ErrInvalid }
	if err := p.RunChecked(t.Context(), "a", "m", "session", nil, reject, accept); err != turn.ErrInvalid {
		t.Fatal(err)
	}
	for _, want := range []bool{false, true} {
		var record telemetry.Record
		if err := p.RunObserved(t.Context(), "a", "m", "session", &record, accept); err != nil || record.Affinity != want {
			t.Fatalf("expected affinity %v, got %v (err %v)", want, record.Affinity, err)
		}
	}
}

func TestChangeCapacityDuringTraffic(t *testing.T) {
	p := pool(1)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ready, done := make(chan string, 3), make(chan error, 3)
	lease := func(name string) chan struct{} {
		stop := make(chan struct{})
		go func() {
			done <- p.Run(ctx, "a", "m", name, func(id string) error {
				ready <- id
				select {
				case <-stop:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}()
		return stop
	}
	next := func() string {
		select {
		case id := <-ready:
			return id
		case <-ctx.Done():
			t.Fatal("no reservation")
			return ""
		}
	}
	queued := func() {
		for p.Status().Queued != 1 {
			if ctx.Err() != nil {
				t.Fatal("no queue")
			}
			time.Sleep(time.Millisecond)
		}
	}
	first := lease("first")
	one := next()
	second := lease("second")
	queued()
	p.SetCapacity("a", 2)
	if two := next(); one == two {
		t.Fatal("same worker leased twice")
	}
	p.SetCapacity("a", 1)
	if s := p.Status().Seats[0]; s.Active != 2 || s.Capacity != 1 {
		t.Fatal(s)
	}
	third := lease("third")
	queued()
	close(first)
	if err := <-done; err != nil || p.Status().Queued != 1 {
		t.Fatal("shrink lost queue", err)
	}
	close(second)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	next()
	close(third)
	if err := <-done; err != nil || p.Status().Seats[0].Active != 0 {
		t.Fatal("leaked lease", err)
	}
}
