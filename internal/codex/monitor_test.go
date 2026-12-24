package codex

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestTurnPreemptsRefresh(t *testing.T) {
	m := new(Monitored)
	m.publish(account.Snapshot{}, errLogin)
	first := m.AccountStatus()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started, exited := make(chan struct{}), make(chan struct{})
	go m.refresh(ctx, func(ctx context.Context) (account.Snapshot, error) {
		close(started)
		<-ctx.Done()
		close(exited)
		return account.Snapshot{Login: account.Verified}, nil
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
	m.publish(account.Snapshot{Login: account.Verified, CheckedAt: 1, Limited: true, Allowed: &denied}, nil)
	m.publish(account.Snapshot{}, turn.ErrUnavailable)
	if m.AccountStatus().CheckedAt != 1 {
		t.Fatal("failed probe changed timestamp")
	}
	m.publish(account.Snapshot{}, errMismatch)
	m.publish(account.Snapshot{Login: account.Verified, CheckedAt: 3}, nil)
	if !m.AccountStatus().Blocked() {
		t.Fatal("missing allowance cleared restriction")
	}
	m.publish(account.Snapshot{Login: account.Verified, Allowed: &allow, CheckedAt: 4}, nil)
	if m.AccountStatus().Blocked() {
		t.Fatal("explicitly permitted but still blocked")
	}
}
