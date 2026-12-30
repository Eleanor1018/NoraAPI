package scheduler

import (
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"slices"
	"testing"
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
