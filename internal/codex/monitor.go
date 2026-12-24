package codex

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Monitored serializes use of the dedicated CLI home. A turn preempts an
// idle refresh, waits for process teardown, then acquires the home itself.
type Monitored struct {
	runner  Runner
	stop    context.CancelFunc
	stopped chan struct{}
	latest  atomic.Pointer[account.Snapshot]
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	done    chan struct{}
}

func (r Runner) Monitor(ctx context.Context, model string) *Monitored {
	return r.monitor(ctx, model, 2*time.Minute)
}

func (r Runner) monitor(parent context.Context, model string, interval time.Duration) *Monitored {
	ctx, stopMonitor := context.WithCancel(parent)
	m := &Monitored{runner: r, stop: stopMonitor, stopped: make(chan struct{})}
	check := func(ctx context.Context) (a account.Snapshot, err error) {
		cliCtx, stop := context.WithCancel(ctx)
		defer stop()
		err = r.withServer(cliCtx, func(s *rpc) error {
			a = s.limits()
			if ctx.Err() == nil && a.Login == account.Verified {
				// Publish the authoritative observation before optional discovery.
				m.publish(a, nil)
				timer := time.AfterFunc(2*time.Second, stop)
				a.Listed = s.listed(model)
				timer.Stop()
			}
			return nil
		})
		return a, err
	}
	m.refresh(ctx, check)
	go func() {
		defer close(m.stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.refresh(ctx, check)
			}
		}
	}()
	return m
}

// Close cancels idle checks and waits for the CLI process, temporary directory
// and exclusive home lock to be cleaned up before the host exits.
func (m *Monitored) Close() {
	m.stop()
	<-m.stopped
}

func (m *Monitored) AccountStatus() *account.Snapshot { return m.latest.Load() }

func (m *Monitored) publish(a account.Snapshot, err error) {
	switch {
	case errors.Is(err, errLogin):
		a = account.Snapshot{Login: account.LoginRequired, CheckedAt: time.Now().Unix()}
	case errors.Is(err, errMismatch):
		a = account.Snapshot{Login: account.Mismatch, CheckedAt: time.Now().Unix()}
	case err != nil:
		return // Keep the last observation and its original timestamp.
	}
	if prev := m.latest.Load(); prev != nil && a.Allowed == nil {
		if a.Login == account.Unconfirmed && (prev.Login == account.LoginRequired || prev.Login == account.Mismatch) {
			return
		}
		a.Limited = prev.Limited
	}
	m.latest.Store(&a)
}

func (m *Monitored) refresh(parent context.Context, check func(context.Context) (account.Snapshot, error)) {
	m.mu.Lock()
	if m.running || m.cancel != nil || parent.Err() != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	m.cancel, m.done = cancel, make(chan struct{})
	m.mu.Unlock()

	a, err := check(ctx)
	m.mu.Lock()
	if ctx.Err() == nil || a.Blocked() || errors.Is(err, errLogin) || errors.Is(err, errMismatch) {
		m.publish(a, err)
	}
	cancel()
	m.cancel = nil
	close(m.done)
	m.mu.Unlock()
}

func (m *Monitored) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return turn.ErrBusy
	}
	m.running = true
	done := m.done
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()
	if done != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
	}
	// A negative observation can arrive before the next gateway heartbeat.
	if m.latest.Load().Blocked() {
		return turn.ErrUnavailable
	}
	err := m.runner.Run(ctx, req, emit)
	if errors.Is(err, errLogin) || errors.Is(err, errMismatch) {
		m.publish(account.Snapshot{}, err)
		return turn.ErrUnavailable
	}
	return err
}
