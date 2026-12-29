package account

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const RefreshInterval = 2 * time.Minute

// Provider reports only structured observations. Both methods are serialized,
// and must finish using the callback before returning.
type Provider interface {
	ProbeModels(context.Context, []string, func(Snapshot)) (Snapshot, error)
	RunObserved(context.Context, turn.Request, turn.Emit, []string, func(Snapshot)) error
}

// Monitored serializes use of the dedicated CLI home. A turn preempts an
// idle refresh and waits until the probe has released the provider.
type Monitored struct {
	runner   Provider
	models   []string
	provider string
	stop     context.CancelFunc
	stopped  chan struct{}
	latest   atomic.Pointer[Snapshot]
	mu       sync.Mutex
	running  bool
	cancel   context.CancelFunc
	done     chan struct{}
}

func Monitor(parent context.Context, r Provider, provider, model string, interval time.Duration) *Monitored {
	return MonitorModels(parent, r, provider, []string{model}, interval)
}

func MonitorModels(parent context.Context, r Provider, provider string, models []string, interval time.Duration) *Monitored {
	ctx, stopMonitor := context.WithCancel(parent)
	m := &Monitored{runner: r, provider: provider, models: slices.Clone(models), stop: stopMonitor, stopped: make(chan struct{})}
	check := func(ctx context.Context) (Snapshot, error) {
		return r.ProbeModels(ctx, m.models, m.Observe)
	}
	m.refresh(ctx, check)
	// Only periodic checks may yield to a pending client handoff. Evaluate
	// the guard inside refresh, while foreground turns are excluded.
	periodic := func(ctx context.Context) (Snapshot, error) {
		if guard, ok := r.(interface{ BeforeRefresh(context.Context) error }); ok {
			if err := guard.BeforeRefresh(ctx); err != nil {
				return Snapshot{}, err
			}
		}
		return check(ctx)
	}
	go func() {
		defer close(m.stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.refresh(ctx, periodic)
			}
		}
	}()
	return m
}

// Close cancels idle checks and waits for probe teardown. The owner can then
// close any provider resources retained between calls.
func (m *Monitored) Close() {
	m.stop()
	<-m.stopped
}

func (m *Monitored) AccountStatus() *Snapshot { return m.latest.Load() }

func (m *Monitored) Observe(a Snapshot) { m.publish(a, nil) }

func (m *Monitored) publish(a Snapshot, err error) {
	prev := m.latest.Load()
	if prev != nil && prev.RestartRequired {
		return
	}
	switch {
	case errors.Is(err, ErrLogin):
		a = Snapshot{Login: LoginRequired, CheckedAt: time.Now().Unix()}
	case errors.Is(err, ErrMismatch):
		a = Snapshot{Login: Mismatch, CheckedAt: time.Now().Unix()}
	case err != nil:
		return // Keep the last observation and its original timestamp.
	}
	if errors.Is(err, ErrRestartRequired) {
		a.RestartRequired = true
	}
	if !a.ValidFor(m.models) {
		return
	}
	if prev != nil && a.Login == Unconfirmed && (prev.Login == LoginRequired || prev.Login == Mismatch) {
		// A quota reading cannot verify an account. Keep the login denial
		// while retaining any newly observed restriction.
		if !a.Limited || prev.Limited {
			return
		}
		a = *prev
		a.Limited = true
		a.Allowed = nil
	}
	if prev != nil && a.Allowed == nil {
		a.Limited = a.Limited || prev.Limited
		if a.Login == Verified && prev.Login == Verified && prev.Plan == a.Plan {
			a.Primary = retainEvent(a.Primary, prev.Primary, a.CheckedAt)
			a.Secondary = retainEvent(a.Secondary, prev.Secondary, a.CheckedAt)
		}
	}
	m.latest.Store(&a)
}

// A login-only probe does not refresh usage. Keep the original observation
// time until reset, or at most one window when the CLI omits a reset.
func retainEvent(current, prior *Window, now int64) *Window {
	if current != nil || prior == nil || prior.ObservedAt == 0 || now < prior.ObservedAt {
		return current
	}
	until := prior.ObservedAt + prior.Minutes*60
	if prior.Reset > 0 {
		until = min(until, prior.Reset)
	}
	if now >= until {
		return nil
	}
	return prior
}

func (m *Monitored) refresh(parent context.Context, check func(context.Context) (Snapshot, error)) {
	m.mu.Lock()
	if a := m.latest.Load(); m.running || m.cancel != nil || parent.Err() != nil || (a != nil && a.RestartRequired) {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	m.cancel, m.done = cancel, make(chan struct{})
	m.mu.Unlock()

	a, err := check(ctx)
	m.mu.Lock()
	if ctx.Err() == nil || a.Blocked() || errors.Is(err, ErrLogin) || errors.Is(err, ErrMismatch) {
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
	a := m.latest.Load()
	if (len(m.models) > 0 && !slices.Contains(m.models, req.Model)) ||
		(len(m.models) > 1 && (a == nil || a.Login != Verified)) || !a.CanDispatchModel(m.provider, req.Model) {
		return turn.ErrUnavailable
	}
	err := m.runner.RunObserved(ctx, req, emit, m.models, m.Observe)
	if errors.Is(err, ErrLogin) || errors.Is(err, ErrMismatch) {
		m.publish(Snapshot{}, err)
		return turn.ErrUnavailable
	}
	return err
}
