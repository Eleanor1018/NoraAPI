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
	p.SetPaused("s", "codex", true)
	p.ObserveRunner("b", &account.Snapshot{Login: account.Verified, CheckedAt: 2}, true)
	if len(p.PausedProviders("s")) == 0 {
		t.Fatal("resumed seat")
	}
	p.SetPaused("s", "", false)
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

func TestBlockedReconnectRejectsQueue(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{ID: "r", Seat: "s", Model: "m", Provider: "codex"}}, 1, 5*time.Second)
	p.Observe("r", true)
	var record telemetry.Record
	done := make(chan error, 1)
	err := p.Run(t.Context(), "s", "m", "first", func(id string) error {
		go func() { done <- p.RunObserved(t.Context(), "s", "m", "second", &record, accept) }()
		for until := time.Now().Add(time.Second); p.Status().Queued != 1; {
			if time.Now().After(until) {
				t.Fatal("request did not queue")
			}
			time.Sleep(time.Millisecond)
		}
		p.Observe(id, false)
		return nil
	})
	if err != nil || p.Status().Queued != 1 {
		t.Fatal("probe loss should keep existing queue", err)
	}
	p.ObserveRunner("r", &account.Snapshot{Login: account.LoginRequired, CheckedAt: 1}, true)
	select {
	case err := <-done:
		if err != turn.ErrUnavailable || record.Reason != "account_unavailable" {
			t.Fatal(record, err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked reconnect did not wake queued request")
	}
}

func TestNewSubscriptionsNeedVerifiedIdentity(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{Provider: "gemini", AuthMode: account.Subscription, ID: "r", Seat: "s", Model: "m"}}, 1, time.Second)
	for _, a := range []*account.Snapshot{nil, {Login: account.Unconfirmed, CheckedAt: 1}} {
		p.ObserveRunner("r", a, true)
		var rec telemetry.Record
		if err := p.RunObserved(t.Context(), "s", "m", "", &rec, accept); err != turn.ErrUnavailable || rec.Reason != "account_unavailable" {
			t.Fatal(err, rec.Reason)
		}
	}
	p.ObserveRunner("r", &account.Snapshot{Login: account.Verified, CheckedAt: 2}, true)
	if err := p.Run(t.Context(), "s", "m", "", accept); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityNeedsCurrentModelListing(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{Provider: "antigravity", ID: "r", Seat: "s", Model: "m"}}, 1, time.Second)
	yes, no := true, false
	for _, listed := range []*bool{nil, &yes, &no, &yes, nil} {
		p.ObserveRunner("r", &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: listed}, true)
		var rec telemetry.Record
		err := p.RunObserved(t.Context(), "s", "m", "thread", &rec, accept)
		if listed != nil && *listed {
			if err != nil {
				t.Fatal(err)
			}
		} else if err != turn.ErrUnavailable || rec.Reason != "account_unavailable" {
			t.Fatal("accepted missing or unavailable model", err, rec.Reason)
		}
	}
}

func TestSubscriptionModelsShareCapacityAndRecoverIndependently(t *testing.T) {
	p := New([]Seat{{ID: "s", Capacity: 3}}, []Worker{{Provider: "antigravity", ID: "r", Seat: "s", Model: "a", Models: []string{"a", "b"}}}, 0, time.Second)
	run := func(model string, want error) {
		t.Helper()
		if got := p.Run(t.Context(), "s", model, "", accept); got != want {
			t.Fatalf("%s: got %v want %v", model, got, want)
		}
	}
	observe := func(a, b bool) {
		p.ObserveRunner("r", &account.Snapshot{Login: account.Verified, CheckedAt: 1, ModelListings: map[string]bool{"a": a, "b": b}}, true)
	}
	observe(true, true)
	if err := p.Run(t.Context(), "s", "a", "first", func(string) error {
		run("b", turn.ErrBusy)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	observe(false, true)
	run("a", turn.ErrUnavailable)
	run("b", nil)
	p.Observe("r", false)
	run("b", turn.ErrUnavailable)
	p.Observe("r", true)
	run("a", turn.ErrUnavailable)
	run("b", turn.ErrUnavailable)
	observe(true, false)
	run("a", nil)
	run("b", turn.ErrUnavailable)
	if err := p.Run(t.Context(), "s", "a", "", func(string) error { return turn.ErrQuota }); err != turn.ErrQuota {
		t.Fatal(err)
	}
	observe(true, true)
	run("a", turn.ErrBusy)
	run("b", turn.ErrBusy)
	p.SetPaused("s", "antigravity", false)
	run("b", nil)
}
