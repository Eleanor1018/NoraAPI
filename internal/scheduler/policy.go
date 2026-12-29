package scheduler

import (
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
)

// Policy controls selection among authorized, available replicas only.
// Lower remaining quota is a preference, never proof of unavailability.
type Policy struct {
	Priority       int `json:"priority"`
	Weight         int `json:"weight"`
	ReservePercent int `json:"reserve_percent"`
}

func (s Policy) Valid(mode string) bool {
	return s.Priority >= 0 && s.Priority <= 1000 && s.Weight >= 1 && s.Weight <= 1000 &&
		s.ReservePercent >= 0 && s.ReservePercent < 100 && (s.ReservePercent == 0 || mode == account.Subscription)
}

func (p *Pool) Policy(id string) (Policy, string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	if w == nil {
		return Policy{}, "", false
	}
	return w.Scheduling, w.AuthMode, true
}

// SetPolicy preserves registrations, active leases, RPM and health.
func (p *Pool) SetPolicy(id string, policy Policy) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	if w == nil || !policy.Valid(w.AuthMode) {
		return false
	}
	if w.Scheduling != policy {
		w.Scheduling = policy
		for _, m := range w.models() {
			delete(p.credits, route{w.Seat, m})
		}
		p.dispatch()
	}
	return true
}

// Use the same five-minute freshness bound as the account console. An
// identity-only probe cannot refresh an older event-derived window.
func (w *Worker) inReserve(now time.Time) bool {
	a := w.Account
	if w.Scheduling.ReservePercent == 0 || a == nil || a.Login != account.Verified || !a.Valid() {
		return false
	}
	fresh := func(at int64) bool {
		age := now.Unix() - at
		return age >= -60 && age <= 300
	}
	if !fresh(a.CheckedAt) {
		return false
	}
	for _, window := range []*account.Window{a.Primary, a.Secondary} {
		if window == nil || (window.Reset != 0 && window.Reset <= now.Unix()) {
			continue
		}
		if window.ObservedAt != 0 && !fresh(window.ObservedAt) {
			continue
		}
		if 100-*window.Used <= w.Scheduling.ReservePercent {
			return true
		}
	}
	return false
}
