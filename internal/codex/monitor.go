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
		}
		return nil
	})
	return a, err
}
