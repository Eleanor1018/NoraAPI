package scheduler

import (
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// ModelCheck belongs to one active registration, never to an entire seat.
// A failed check carries forward the previous block until positive verification.
type ModelCheck struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	Blocked   bool      `json:"blocked"`
}

// Publish an immutable snapshot. Status readers may still hold the old map.
func (w *Worker) setCheck(model, status string, blocked bool) {
	w.ModelChecks = maps.Clone(w.ModelChecks)
	w.ModelChecks[model] = ModelCheck{Status: status, CheckedAt: time.Now().UTC(), Blocked: blocked}
}

func (w *Worker) observeDenial(s *Seat, model string, err error) {
	switch {
	case errors.Is(err, turn.ErrQuota):
		s.setPaused(w.Provider, true)
	case errors.Is(err, turn.ErrModelDenied):
		w.setCheck(model, "denied", true)
	}
}

// TryModelCheck pins a subscription trial to exactly one published grant.
// Reserve without queueing or affinity. Only the model's own denial is bypassed.
// The caller must finish the lease once, after the Runner's terminal event.
func (p *Pool) TryModelCheck(id, model string, revision uint64) (string, func(error) ModelCheck) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	now := time.Now()
	if w == nil || w.ModelChecks == nil || w.RunnerRevision != revision || w.Pending || w.Busy ||
		!slices.Contains(w.models(), model) || now.Before(w.waitingUntil) || w.baseReadiness(model, now) != "" ||
		w.Account == nil || w.Account.Login != account.Verified || !w.Account.ValidFor(w.models()) {
		return "", nil
	}
	s := p.seats[w.Seat]
	if s.Active >= s.Capacity || slices.Contains(s.PausedProviders, w.Provider) {
		return "", nil
	}
	s.Active++
	w.Active++
	w.Busy = true
	return s.ID, func(err error) ModelCheck {
		p.mu.Lock()
		defer p.mu.Unlock()
		w.observeDenial(s, model, err)
		switch {
		case err == nil:
			w.setCheck(model, "passed", false)
		case !errors.Is(err, turn.ErrModelDenied):
			w.setCheck(model, "failed", w.ModelChecks[model].Blocked)
		}
		s.Active--
		w.Active--
		w.Busy = false
		p.dispatch()
		return w.ModelChecks[model]
	}
}
