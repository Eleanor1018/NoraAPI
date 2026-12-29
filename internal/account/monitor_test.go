package account

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestTurnPreemptsRefresh(t *testing.T) {
	m := new(Monitored)
	m.publish(Snapshot{}, ErrLogin)
	first := m.AccountStatus()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started, exited := make(chan struct{}), make(chan struct{})
	go m.refresh(ctx, func(ctx context.Context) (Snapshot, error) {
		close(started)
		<-ctx.Done()
		close(exited)
		return Snapshot{Login: Verified}, nil
	})
	<-started
	if err := m.Run(ctx, turn.Request{}, nil); !errors.Is(err, turn.ErrUnavailable) || ctx.Err() != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	default:
		t.Fatal("turn did not wait for teardown")
	}
	if m.AccountStatus() != first {
		t.Fatal("cancelled refresh published partial results")
	}
}

func TestAccountRecovery(t *testing.T) {
	m := new(Monitored)
	allow := true
	denied := false
	m.publish(Snapshot{Login: Verified, CheckedAt: 1, Limited: true, Allowed: &denied}, nil)
	m.publish(Snapshot{}, turn.ErrUnavailable)
	if m.AccountStatus().CheckedAt != 1 {
		t.Fatal("failed probe changed timestamp")
	}
	m.publish(Snapshot{}, ErrMismatch)
	m.publish(Snapshot{Login: Verified, CheckedAt: 3}, nil)
	if !m.AccountStatus().Blocked() {
		t.Fatal("missing allowance cleared restriction")
	}
	m.publish(Snapshot{Login: Verified, Allowed: &allow, CheckedAt: 4}, nil)
	if m.AccountStatus().Blocked() {
		t.Fatal("explicitly permitted but still blocked")
	}
}

func TestEventWindowFreshness(t *testing.T) {
	m := new(Monitored)
	used := 31
	sample := Snapshot{Login: Verified, Plan: "max", CheckedAt: 100, Primary: &Window{ObservedAt: 100, Minutes: 300, Used: &used, Reset: 200}}
	m.Observe(sample)
	m.Observe(Snapshot{Login: Verified, Plan: "max", CheckedAt: 150})
	if a := m.AccountStatus(); a.Primary == nil || a.Primary.ObservedAt != 100 || a.CheckedAt != 150 {
		t.Fatal("login lost or refreshed usage")
	}
	m.Observe(Snapshot{Login: Verified, Plan: "max", CheckedAt: 200})
	if m.AccountStatus().Primary != nil {
		t.Fatal("expired window")
	}
	m.Observe(sample)
	m.publish(Snapshot{}, ErrMismatch)
	if m.AccountStatus().Primary != nil {
		t.Fatal("disclosed another account's usage")
	}
}

func TestAntigravityRechecksCatalogBeforeHeartbeat(t *testing.T) {
	m := &Monitored{provider: "antigravity"}
	listed, missing := true, false
	m.Observe(Snapshot{Login: Verified, CheckedAt: 12, Listed: &listed})
	if !m.AccountStatus().CanDispatch(m.provider) {
		t.Fatal("listed model unavailable")
	}
	for _, s := range []Snapshot{{Login: Verified, CheckedAt: 13, Listed: &missing}, {Login: Verified, CheckedAt: 14}, {Login: Unconfirmed, CheckedAt: 15, Listed: &listed}} {
		m.Observe(s)
		if err := m.Run(t.Context(), turn.Request{}, nil); !errors.Is(err, turn.ErrUnavailable) {
			t.Fatal(err)
		}
	}
}

func TestRecoveryRequiresSeparateLoginQuotaAndModelEvidence(t *testing.T) {
	m := &Monitored{provider: "antigravity", models: []string{"a", "b"}}
	allowed, denied := true, false
	m.Observe(Snapshot{Login: Mismatch, CheckedAt: 1})
	m.Observe(Snapshot{Login: Unconfirmed, CheckedAt: 2, Allowed: &denied, Limited: true})
	m.Observe(Snapshot{Login: Unconfirmed, CheckedAt: 3, Allowed: &allowed})
	if got := m.AccountStatus(); got.Login != Mismatch || !got.Limited || got.CheckedAt != 1 {
		t.Fatalf("quota report replaced login check: %+v", got)
	}
	listings := map[string]bool{"a": true, "b": false}
	m.Observe(Snapshot{Login: Verified, CheckedAt: 4, ModelListings: listings})
	if !m.AccountStatus().Limited {
		t.Fatal("catalog cleared quota")
	}
	m.publish(Snapshot{}, turn.ErrUnavailable)
	if got := m.AccountStatus(); !got.Limited || got.CheckedAt != 4 {
		t.Fatal("network failure refreshed status")
	}
	m.Observe(Snapshot{Login: Verified, CheckedAt: 5, Allowed: &allowed})
	if m.AccountStatus().CanDispatch(m.provider) {
		t.Fatal("quota cleared missing catalog")
	}
	m.Observe(Snapshot{Login: Verified, CheckedAt: 6, ModelListings: listings})
	got := m.AccountStatus()
	if !got.CanDispatchModel(m.provider, "a") || got.CanDispatchModel(m.provider, "b") {
		t.Fatal("model grant recovered without listing")
	}
	for _, model := range []string{"b", "foreign"} {
		if err := m.Run(t.Context(), turn.Request{Model: model}, nil); err != turn.ErrUnavailable {
			t.Fatal(err)
		}
	}
}
