package scheduler

import (
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestRegistrationEditRequiresIdleDrain(t *testing.T) {
	spec := Worker{ID: "r", Seat: "s", Model: "one", RunnerRevision: 1}
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{spec}, 4, time.Second)
	p.Observe("r", true)
	if p.CanChangeRunner("r", 1) {
		t.Fatal("not drained")
	}
	if err := p.Run(t.Context(), "s", "one", "session", func(string) error {
		p.Drain("r", true)
		if p.CanChangeRunner("r", 1) {
			t.Fatal("active lease")
		}
		return turn.ErrModelDenied
	}); err != turn.ErrModelDenied {
		t.Fatal(err)
	}
	if !p.CanChangeRunner("r", 1) || p.CanChangeRunner("r", 2) {
		t.Fatal("wrong revision")
	}
	spec.RunnerRevision = 2
	spec.Models = []string{"one", "two"}
	p.ChangeRunner("r", &spec)
	w := p.Status().Workers[0]
	if !w.Draining || w.Healthy || w.Online || w.Account != nil || !w.ModelChecks["one"].Blocked || !slices.Equal(p.Models("s"), spec.Models) {
		t.Fatal(w)
	}
	p.ChangeRunner("r", nil)
	if p.Enabled("r") || len(p.Models("s")) > 0 || len(p.Status().Workers) > 0 {
		t.Fatal("retired worker visible")
	}
}

func TestQueuedRunnerAcceptsAdditionButNotReusedID(t *testing.T) {
	for _, edit := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			existing := Worker{ID: "original", Seat: "s", Model: "m", RunnerRevision: 1}
			retired := existing
			retired.ID = "retired"
			p := New([]Seat{{ID: "s", Capacity: 2}}, []Worker{existing, retired}, 3, time.Minute)
			p.Observe("original", true)
			p.Drain("retired", true)
			if err := p.Run(t.Context(), "s", "m", "", func(string) error {
				chosen := make(chan string, 1)
				done := make(chan error, 1)
				go func() { done <- p.Run(t.Context(), "s", "m", "", func(id string) error { chosen <- id; return nil }) }()
				synctest.Wait()
				if p.Status().Queued != 1 {
					t.Fatal("not queued")
				}
				if edit {
					changed := retired
					changed.RunnerRevision = 2
					changed.Model = "other"
					p.ChangeRunner("retired", &changed)
				}
				p.ChangeRunner("retired", nil)
				retired.RunnerRevision = 3
				p.Extend(nil, []Worker{retired})
				p.Observe("retired", true)
				synctest.Wait()
				if p.Status().Queued != 1 {
					t.Fatal("reused ID inherited old work")
				}
				fresh := existing
				fresh.ID = "new"
				p.Extend(nil, []Worker{fresh})
				p.Observe("new", true)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if got := <-chosen; got != "new" {
					t.Fatal(got)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
