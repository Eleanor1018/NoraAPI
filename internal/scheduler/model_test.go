package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func modelPool() *Pool {
	p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{ID: "r", Seat: "s", Model: "sol", Models: []string{"sol", "luna"}}}, 2, time.Second)
	p.ObserveRunner("r", &account.Snapshot{Login: account.Verified, CheckedAt: 1}, true)
	return p
}

func TestModelDenialAndExplicitRecovery(t *testing.T) {
	p := modelPool()
	previous := p.Status()
	calls := 0
	run := func(m string, result error) error {
		return p.Run(t.Context(), "s", m, "", func(id string) error { calls++; return result })
	}
	if run("sol", turn.ErrUnavailable) != turn.ErrUnavailable || run("sol", turn.ErrModelDenied) != turn.ErrModelDenied || calls != 2 {
		t.Fatal("transient failure incorrectly blocked the model")
	}
	if len(previous.Workers[0].ModelChecks) > 0 {
		t.Fatal("old snapshot mutated")
	}
	p.ObserveRunner("r", &account.Snapshot{Login: account.Verified, CheckedAt: 2}, true)
	if run("sol", nil) != turn.ErrUnavailable || run("luna", nil) != nil || calls != 3 {
		t.Fatal("incorrect denial scope", calls)
	}
	_, finish := p.TryModelCheck("r", "sol", 0)
	if finish == nil {
		t.Fatal("denied model cannot be rechecked")
	}
	if _, busy := p.TryModelCheck("r", "luna", 0); busy != nil || p.Status().Seats[0].Active != 1 {
		t.Fatal("trial overbooked")
	}
	if result := finish(context.DeadlineExceeded); !result.Blocked || result.Status != "failed" || run("sol", nil) != turn.ErrUnavailable {
		t.Fatal(result)
	}
	_, finish = p.TryModelCheck("r", "sol", 0)
	if result := finish(nil); result.Blocked || result.Status != "passed" || run("sol", nil) != nil {
		t.Fatal(result)
	}
	_, finish = p.TryModelCheck("r", "luna", 0)
	if result := finish(turn.ErrQuota); result.Status != "failed" || run("sol", nil) != turn.ErrBusy {
		t.Fatal(result)
	}
	if _, finish = p.TryModelCheck("r", "sol", 0); finish != nil {
		t.Fatal("ignored shared quota")
	}
}

func TestModelChecksRespectGrantsAndHealth(t *testing.T) {
	p := modelPool()
	refuse := func(m string, rev uint64) {
		t.Helper()
		if _, finish := p.TryModelCheck("r", m, rev); finish != nil {
			t.Fatal("unexpected trial")
		}
	}
	refuse("ungranted", 0)
	refuse("sol", 1)
	p.Drain("r", true)
	refuse("sol", 0)
	p.Drain("r", false)
	p.Observe("r", false)
	refuse("sol", 0)
	p.ObserveRunner("r", &account.Snapshot{Login: account.LoginRequired, CheckedAt: 1}, true)
	refuse("sol", 0)
}

func TestDeniedReplicaDoesNotPreventOtherReplica(t *testing.T) {
	p := modelPool()
	p.Extend(nil, []Worker{{ID: "other", Seat: "s", Model: "sol"}})
	p.Observe("other", true)
	_, finish := p.TryModelCheck("r", "sol", 0)
	if result := finish(turn.ErrModelDenied); result.Status != "denied" || !result.Blocked {
		t.Fatal(result)
	}
	if err := p.Run(t.Context(), "s", "sol", "", func(id string) error {
		if id != "other" {
			t.Fatal(id)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
