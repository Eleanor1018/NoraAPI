package scheduler

import (
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
)

func TestPolicyBounds(t *testing.T) {
	p := pool(1)
	if _, _, ok := p.Policy("missing"); ok {
		t.Fatal("unknown instance")
	}
	if s, mode, ok := p.Policy("a1"); !ok || mode != account.Subscription || s != (Policy{Weight: 1}) {
		t.Fatal("wrong defaults")
	}
	for _, s := range []Policy{{}, {Weight: 1001}, {Weight: 1, Priority: -1}, {Weight: 1, Priority: 1001}, {Weight: 1, ReservePercent: -1}, {Weight: 1, ReservePercent: 100}} {
		if p.SetPolicy("a1", s) {
			t.Fatal("accepted", s)
		}
	}
	if !p.SetPolicy("a1", Policy{Priority: 1000, Weight: 1000, ReservePercent: 99}) || (Policy{Weight: 1, ReservePercent: 1}).Valid(account.APIKey) {
		t.Fatal("mode boundaries")
	}
}

func TestReserveUsesFreshVerifiedWindows(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	used := 90
	window := &account.Window{Used: &used, Minutes: 300}
	w := Worker{Scheduling: Policy{Weight: 1, ReservePercent: 10}, Account: &account.Snapshot{CheckedAt: now.Unix(), Login: account.Verified, Secondary: window}}
	if !w.inReserve(now) {
		t.Fatal("threshold")
	}
	for _, update := range []func(){
		func() { used = 89 },
		func() { used = 98; window.ObservedAt = now.Unix() - 301 },
		func() { window.ObservedAt = now.Unix() + 61 },
		func() { window.ObservedAt = now.Unix(); w.Account.CheckedAt = now.Unix() + 61 },
		func() { w.Account.CheckedAt = now.Unix(); window.ObservedAt = 0; window.Reset = now.Unix() },
		func() { window.Reset = 0; w.Account.Login = account.Unconfirmed },
		func() { w.Account = nil },
	} {
		update()
		if w.inReserve(now) {
			t.Fatal("treated unverified or expired quota as low")
		}
	}
}
