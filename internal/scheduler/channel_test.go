package scheduler

import (
	"slices"
	"testing"
	"time"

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
		p.ReplaceAPI(spec)
		if run("x", accept) != turn.ErrModel || len(p.Models("a")) != 0 {
			t.Fatal("withdrawal left a route")
		}
		spec.Pending = false
		spec.Models, spec.Model = []string{"y", "z"}, "y"
		p.ReplaceAPI(spec)
		if run("z", accept) != turn.ErrBusy {
			t.Fatal("replaced in-flight lease")
		}
		return nil
	}); err != nil || run("z", accept) != nil || run("x", accept) != turn.ErrModel {
		t.Fatal("failed to replace models or release old lease", err)
	}
	spec.RPM = 1
	p.ReplaceAPI(spec)
	if run("z", accept) != nil {
		t.Fatal("no initial rate token")
	}
	p.ReplaceAPI(spec)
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
	p.ReplaceAPI(spec)
	if p.Run(t.Context(), "a", "m", "", accept) != turn.ErrUnavailable {
		t.Fatal("re-enabled a drained channel")
	}
	p.Drain(spec.ID, false)
	if p.Run(t.Context(), "a", "m", "", accept) != nil {
		t.Fatal("resume")
	}
	spec.Pending = true
	spec.Version++
	p.ReplaceAPI(spec)
	if p.Status().Completed != 1 {
		t.Fatal("withdrawal dropped cumulative request counts")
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
	p.ReplaceAPI(spec)
	if !now.Before(w.unavailableUntil) || !now.Before(w.limitedUntil) || w.consecutive != 1 {
		t.Fatal("model edit cleared upstream health")
	}
	spec.Version++
	p.RotateAPI(spec)
	if !w.unavailableUntil.IsZero() || !w.limitedUntil.IsZero() || w.consecutive != 0 {
		t.Fatal("replacement inherited upstream health")
	}
	if p.Run(t.Context(), "a", "other", "", accept) != turn.ErrBusy {
		t.Fatal("rotation refilled the local RPM budget")
	}
}
