package scheduler

import (
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestRunnerReadinessOverridesAffinity(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{ID: "a", Provider: "codex", Model: "m", Seat: "s"}, {ID: "b", Provider: "codex", Model: "m", Seat: "s"}, {ID: "api", Kind: API, Model: "other", Seat: "s"}}, 1, time.Second)
	trial := func(want string) {
		t.Helper()
		if err := p.Run(t.Context(), "s", "m", "thread", func(id string) error {
			if id != want {
				t.Errorf("selected %s want %s", id, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	p.Observe("a", true)
	trial("a")
	p.Observe("b", true)
	p.ObserveRunner("a", &account.Snapshot{Login: account.LoginRequired, CheckedAt: 1}, true)
	if w := p.Status().Workers[0]; w.Healthy || !w.Online || w.Account == nil || w.LastSeen == nil {
		t.Fatal(w)
	}
	trial("b")
	p.ObserveRunner("b", &account.Snapshot{Login: account.Verified, CheckedAt: 1, Limited: true}, true)
	var rec telemetry.Record
	if err := p.RunObserved(t.Context(), "s", "m", "", &rec, accept); err != turn.ErrUnavailable || rec.Reason != "account_unavailable" {
		t.Fatal(rec, err)
	}
	if err := p.Run(t.Context(), "s", "other", "", accept); err != nil {
		t.Fatal(err)
	}
	p.Drain("b", true)
	p.PauseSeat("s")
	p.ObserveRunner("b", &account.Snapshot{Login: account.Verified, CheckedAt: 2}, true)
	if !p.Paused("s") {
		t.Fatal("resumed seat")
	}
	p.ResumeSeat("s")
	if err := p.Run(t.Context(), "s", "m", "", accept); err != turn.ErrUnavailable {
		t.Fatal("bypassed drain")
	}
	p.Drain("b", false)
	trial("b")
	p.Observe("a", false)
	if w := p.Status().Workers[0]; w.Account != nil || w.Online {
		t.Fatal("retained disconnected account")
	}
}
