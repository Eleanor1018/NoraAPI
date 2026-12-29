package scheduler

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestSharedAPI(t *testing.T) {
	spec := Worker{ID: "c", Kind: API, Seat: "a", Model: "x", Models: []string{"x", "y"}, Capacity: 1}
	p := New([]Seat{{ID: "a", Capacity: 4}}, []Worker{spec}, 0, time.Second)
	run := func(model string, f func(string) error) error {
		return p.Run(t.Context(), "a", model, "", f)
	}
	if !slices.Equal(p.Models("a"), spec.Models) || len(p.Status().Workers) != 1 {
		t.Fatal("expected two names for one worker")
	}
	if err := run("x", func(string) error {
		if run("y", accept) != turn.ErrBusy {
			t.Fatal("capacity multiplied by model count")
		}
		spec.Pending = true
		spec.Version++
		p.ReplaceAPI(spec, false)
		if run("x", accept) != turn.ErrModel || len(p.Models("a")) != 0 {
			t.Fatal("withdrawal left a route")
		}
		spec.Pending = false
		spec.Models, spec.Model = []string{"y", "z"}, "y"
		p.ReplaceAPI(spec, false)
		if run("z", accept) != turn.ErrBusy {
			t.Fatal("replaced in-flight lease")
		}
		return nil
	}); err != nil || run("z", accept) != nil || run("x", accept) != turn.ErrModel {
		t.Fatal("failed to replace models or release old lease", err)
	}
	spec.RPM = 1
	p.ReplaceAPI(spec, false)
	if run("z", accept) != nil {
		t.Fatal("no initial rate token")
	}
	p.ReplaceAPI(spec, false)
	if run("y", accept) != turn.ErrBusy {
		t.Fatal("rate limit multiplied by models or reset on replacement")
	}
}

func TestManagedChannelRetainsDrainAndCounters(t *testing.T) {
	spec := Worker{ID: "paid", Kind: API, Seat: "a", Model: "m", Version: 1, Pending: true, Capacity: 1}
	p := New([]Seat{{ID: "a", Capacity: 1}}, []Worker{spec}, 0, time.Second)
	if p.Activate(spec.ID) || !p.Drain(spec.ID, true) {
		t.Fatal("legacy activation or lost persisted drain")
	}
	spec.Version++
	spec.Pending = false
	p.ReplaceAPI(spec, false)
	if p.Run(t.Context(), "a", "m", "", accept) != turn.ErrUnavailable {
		t.Fatal("re-enabled a drained channel")
	}
	p.Drain(spec.ID, false)
	if p.Run(t.Context(), "a", "m", "", accept) != nil {
		t.Fatal("resume")
	}
	spec.Pending = true
	spec.Version++
	p.ReplaceAPI(spec, false)
	if p.Status().Completed != 1 {
		t.Fatal("withdrawal dropped cumulative request counts")
	}
}

func TestReplaceAPIClearsOnlyOldConnectionHealth(t *testing.T) {
	spec := Worker{ID: "c", Kind: API, Seat: "a", Model: "x", Capacity: 1}
	p := New([]Seat{{ID: "a", Capacity: 1}}, []Worker{spec}, 0, time.Second)
	w := p.workers[spec.ID]
	now := time.Now()
	w.recordAPI(nil, now)
	for range 4 {
		w.recordAPI(turn.ErrUnavailable, now)
	}
	p.ReplaceAPI(spec, false)
	if w.LastSeen == nil || w.consecutive != 1 || w.unavailableUntil.IsZero() {
		t.Fatal("model edit lost connection health")
	}
	p.ReplaceAPI(spec, true)
	if w.LastSeen != nil || w.consecutive != 0 || !w.unavailableUntil.IsZero() ||
		p.Run(t.Context(), "a", "x", "", accept) != nil {
		t.Fatal("replacement inherited original connection health")
	}
}

func TestWithdrawalWakesWaiterBehindActiveSession(t *testing.T) {
	spec := Worker{ID: "old", Kind: API, Seat: "a", Model: "m", Capacity: 1, Version: 1}
	p := New([]Seat{{ID: "a", Capacity: 2}}, []Worker{spec}, 2, 5*time.Second)
	err := p.Run(t.Context(), "a", "m", "session", func(string) error {
		done := make(chan error, 1)
		go func() { done <- p.Run(t.Context(), "a", "m", "session", accept) }()
		for deadline := time.Now().Add(time.Second); p.Status().Queued != 1; {
			if time.Now().After(deadline) {
				t.Fatal("session did not queue")
			}
			time.Sleep(time.Millisecond)
		}
		spec.ID = "new"
		p.Extend(nil, []Worker{spec})
		p.SetAPIState("old", 2, true)
		select {
		case err := <-done:
			if err != turn.ErrModel {
				t.Fatal("old request used a new connection", err)
			}
		case <-time.After(time.Second):
			t.Fatal("withdrawal waited for a stream to finish")
		}
		return nil
	})
	if err != nil || p.Run(t.Context(), "a", "m", "session", accept) != nil {
		t.Fatal("fresh request could not use the replacement")
	}
}

func TestDraftPublicationWhileQueued(t *testing.T) {
	for _, tc := range []struct {
		name            string
		legacy          bool
		editBeforeQueue bool
		withdraw        bool
	}{
		{name: "activate", legacy: true, withdraw: true},
		{name: "enable", withdraw: true},
		{name: "edited draft", editBeforeQueue: true, withdraw: true},
		{name: "edited before queue with original still published", editBeforeQueue: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old := Worker{ID: "old", Kind: API, Seat: "a", Model: "m", Capacity: 1, Version: 1}
				draft := old
				draft.ID, draft.Pending = "draft", true
				if tc.legacy {
					draft.Version = 0
				}
				p := New([]Seat{{ID: "a", Capacity: 2}}, []Worker{old, draft}, 2, time.Minute)
				if tc.editBeforeQueue {
					draft.Version++
					p.ReplaceAPI(draft, true)
				}
				done := make(chan error, 1)
				err := p.Run(t.Context(), "a", "m", "session", func(string) error {
					session := "session" // wait behind the active stream until withdrawal
					if !tc.withdraw {
						session = "independent"
					}
					go func() { done <- p.Run(t.Context(), "a", "m", session, accept) }()
					synctest.Wait()
					if p.Status().Queued != 1 {
						t.Fatal("expected a queued request")
					}
					if tc.legacy {
						p.Activate(draft.ID)
					} else {
						p.SetAPIState(draft.ID, draft.Version+1, false)
					}
					var want error
					if tc.withdraw {
						p.SetAPIState(old.ID, old.Version+1, true)
						want = turn.ErrModel
					}
					synctest.Wait()
					if p.Status().Queued != 0 {
						t.Fatal("request still queued behind the active stream")
					}
					if got := <-done; got != want {
						t.Fatalf("queued request returned %v, want %v", got, want)
					}
					return nil
				})
				if err != nil || p.Run(t.Context(), "a", "m", "fresh", accept) != nil {
					t.Fatal("fresh request failed", err)
				}
			})
		})
	}
}

func TestRotateAPIKeepsLocalBudget(t *testing.T) {
	spec := Worker{ID: "paid", Kind: API, Seat: "a", Model: "m", Version: 1, Capacity: 1, RPM: 1}
	p := New([]Seat{{ID: "a", Capacity: 1}}, []Worker{spec}, 0, time.Second)
	if err := p.Run(t.Context(), "a", "m", "", accept); err != nil {
		t.Fatal(err)
	}
	w := p.workers[spec.ID]
	now := time.Now()
	for range 4 {
		w.recordAPI(turn.ErrUnavailable, now)
	}
	w.recordAPI(&turn.RateLimit{After: time.Minute}, now)

	spec.Version++
	spec.Model = "other"
	p.ReplaceAPI(spec, false)
	if !now.Before(w.unavailableUntil) || !now.Before(w.limitedUntil) || w.consecutive != 1 {
		t.Fatal("model edit cleared upstream health")
	}
	spec.Version++
	p.ReplaceAPI(spec, true)
	if !w.unavailableUntil.IsZero() || !w.limitedUntil.IsZero() || w.consecutive != 0 {
		t.Fatal("replacement inherited upstream health")
	}
	if p.Run(t.Context(), "a", "other", "", accept) != turn.ErrBusy {
		t.Fatal("rotation refilled the local RPM budget")
	}
}

func TestSharedRPMWhileCheckingLease(t *testing.T) {
	for _, outcome := range []string{"reject", "cancel", "commit"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := New([]Seat{{ID: "s", Capacity: 2}}, []Worker{{ID: "a", Seat: "s", Model: "m", Kind: API, Capacity: 2, RPM: 1}}, 2, time.Minute)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var rec, queued telemetry.Record
				done := make(chan error, 1)
				check := func(string) error {
					go func() {
						done <- p.RunObserved(t.Context(), "s", "m", "second", &queued, func(string) error {
							queued.Outcome = telemetry.Completed
							return nil
						})
					}()
					synctest.Wait()
					if p.Status().Queued != 1 {
						t.Fatal("unconfirmed token was not reserved")
					}
					switch outcome {
					case "reject":
						return turn.ErrInvalid
					case "cancel":
						cancel()
					}
					return nil
				}
				err := p.RunChecked(ctx, "s", "m", "first", &rec, check, func(string) error {
					if outcome != "commit" {
						t.Fatal("executed without a valid lease")
					}
					rec.Outcome = telemetry.Completed
					if p.Status().Queued != 0 {
						t.Fatal("waiter stalled behind a running stream")
					}
					return nil
				})
				waitErr := <-done
				if outcome == "commit" {
					if err != nil || waitErr != turn.ErrBusy || queued.Reason != "rate_limited" {
						t.Fatal(err, waitErr, queued.Reason)
					}
				} else if err == nil || waitErr != nil || rec.Backend != "" {
					t.Fatal("invalid lease spent budget", err, waitErr, rec.Backend)
				}
				if s := p.Status(); s.Completed != 1 || s.Failed != 0 || s.Workers[0].reserved != 0 {
					t.Fatal("wrong counters after release")
				}
			})
		})
	}
}
