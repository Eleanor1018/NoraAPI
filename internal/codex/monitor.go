package codex

import (
	"context"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func (r Runner) Monitor(ctx context.Context, model string) *account.Monitored {
	return account.Monitor(ctx, r, "codex", model, account.RefreshInterval)
}

// BeforeRefresh runs only for periodic probes. A foreground turn cancels
// this wait immediately, before its cancellation can kill a busy app-server.
func (r Runner) BeforeRefresh(ctx context.Context) error {
	if r.slot == nil {
		return nil
	}
	const quiet = 2 * time.Second
	r.slot.mu.Lock()
	p := r.slot.proc
	var delay time.Duration
	if p != nil && p.served && r.slot.idle != nil {
		// Only foreground leases set the deadline on a used CLI.
		delay = time.Until(r.slot.idleUntil.Add(quiet - idleLimit))
	}
	pending := p != nil && p.pending != nil
	r.slot.mu.Unlock()
	if pending {
		return turn.ErrBusy
	}
	if delay <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

func (r Runner) RunObserved(ctx context.Context, req turn.Request, emit turn.Emit, _ []string, _ func(account.Snapshot)) error {
	return r.Run(ctx, req, emit)
}

func (r Runner) Probe(ctx context.Context, model string, publish func(account.Snapshot)) (account.Snapshot, error) {
	return r.ProbeModels(ctx, []string{model}, publish)
}

func (r Runner) ProbeModels(ctx context.Context, models []string, publish func(account.Snapshot)) (a account.Snapshot, err error) {
	cliCtx, stop := context.WithCancel(ctx)
	defer stop()
	err = r.withServer(cliCtx, func(s *rpc) error {
		a = s.limits()
		if ctx.Err() == nil && a.Login == account.Verified {
			// Publish the authoritative observation before optional discovery.
			if publish != nil {
				publish(a)
			}
			timer := time.AfterFunc(2*time.Second, stop)
			s.listModels(&a, models)
			timer.Stop()
		}
		if a.Login != account.Verified || a.Blocked() || (a.Listed == nil && a.ModelListings == nil) {
			s.retire = true
		} else {
			// Only a complete, affirmative observation can extend a blank lease.
			s.probeReady = a.Allowed != nil && *a.Allowed && a.ValidFor(models) && a.Plan == s.plan
			for _, model := range models {
				if listed := a.ListedFor(model); listed == nil || !*listed {
					s.probeReady = false
					break
				}
			}
		}
		return nil
	})
	return a, err
}
