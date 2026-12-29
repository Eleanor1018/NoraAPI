package scheduler

import (
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Drive a health/configuration change inside the lock-free authorization
// callback. A reservation is not permission to contact the upstream yet.
func TestSubscriptionChangeDuringAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		want         error
	}{
		{"pause", "seat_paused", turn.ErrBusy},
		{"model", "account_unavailable", turn.ErrUnavailable},
		{"disconnect", "no_healthy_backend", turn.ErrUnavailable},
		{"drain", "model_unavailable", turn.ErrModel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{ID: "w", Seat: "s", Kind: Runner, Provider: "antigravity", AuthMode: account.Subscription, Model: "a", Models: []string{"a", "b"}}}, 1, time.Second)
			report := func(listed bool) {
				p.ObserveRunner("w", &account.Snapshot{Login: account.Verified, CheckedAt: 1, ModelListings: map[string]bool{"a": listed, "b": true}}, true)
			}
			report(true)
			var rec telemetry.Record
			check := func(id string) error {
				switch tc.name {
				case "pause":
					p.SetPaused("s", "antigravity", true)
				case "model":
					report(false)
				case "disconnect":
					p.Observe(id, false)
				case "drain":
					p.Drain(id, true)
				}
				return nil
			}
			err := p.RunChecked(t.Context(), "s", "a", "thread", &rec, check, func(string) error {
				t.Fatal("contacted an unavailable runner")
				return nil
			})
			if err != tc.want || rec.Reason != tc.reason || rec.Backend != "" || rec.Selection != "" {
				t.Fatal(err, rec)
			}
			if s := p.Status(); s.Seats[0].Active != 0 || s.Workers[0].Active != 0 || s.Completed+s.Failed != 0 {
				t.Fatal("retained reservation or counted a dispatch")
			}
			p.SetPaused("s", "antigravity", false)
			p.Drain("w", false)
			report(true)
			var retry telemetry.Record
			if err := p.RunObserved(t.Context(), "s", "a", "thread", &retry, accept); err != nil || retry.Affinity {
				t.Fatal("rejected lease changed affinity or blocked recovery", err, retry)
			}
		})
	}
}
