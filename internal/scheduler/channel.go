package scheduler

import (
	"errors"
	"slices"
	"time"

	"golang.org/x/time/rate"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func (w *Worker) models() []string {
	if len(w.Models) == 0 {
		return []string{w.Model}
	}
	return w.Models
}

// ReplaceAPI changes a validated connection in place. Old leases still own
// their slots, including when capacity shrinks. Neither a model edit nor a
// disable/enable cycle refills the connection's token bucket. Returns active leases.
func (p *Pool) ReplaceAPI(spec Worker, newConnection bool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[spec.ID]
	p.removeAPIRoutes(w)
	if newConnection {
		// Vendor feedback belongs to the old endpoint and credential. Local
		// limits, active leases, drain state and request counters belong to the ID.
		w.limitedUntil, w.unavailableUntil = time.Time{}, time.Time{}
		w.consecutive, w.LastSeen = 0, nil
	}
	w.replaced = true
	p.configureAPI(w, spec)
	if !w.Pending {
		p.addRoute(w)
	}
	p.dispatch()
	return w.Active
}

// SetAPIState preserves the binding and its budget across verification and
// activation. The management version still invalidates stale trial results. Returns active leases.
func (p *Pool) SetAPIState(id string, version uint64, pending bool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	w.Version = version
	if w.Pending == pending {
		return w.Active
	}
	if pending {
		p.removeAPIRoutes(w)
	} else {
		p.addRoute(w)
	}
	w.Pending = pending
	p.dispatch()
	return w.Active
}

func (p *Pool) removeAPIRoutes(w *Worker) {
	if w.Pending {
		return
	}
	for _, model := range w.models() {
		r := route{w.Seat, model}
		delete(p.credits, r)
		peers := slices.DeleteFunc(p.routes[r], func(other *Worker) bool { return other == w })
		if len(peers) == 0 {
			delete(p.routes, r)
		} else {
			p.routes[r] = peers
		}
	}
}

func (p *Pool) configureAPI(w *Worker, spec Worker) {
	p.revision++
	w.registered = p.revision
	w.Provider, w.Protocol = spec.Provider, spec.Protocol
	w.Model, w.Models, w.Version = spec.Model, spec.Models, spec.Version
	w.Pending, w.Capacity, w.RPM = spec.Pending, max(1, spec.Capacity), spec.RPM
	w.Busy = w.Active >= w.Capacity
	if w.RPM == 0 {
		delete(p.rates, w.ID)
	} else if limiter := p.rates[w.ID]; limiter != nil {
		limiter.SetLimit(rate.Limit(w.RPM) / 60)
		limiter.SetBurst(min(w.RPM, w.Capacity))
	} else {
		p.rates[w.ID] = rate.NewLimiter(rate.Limit(w.RPM)/60, min(w.RPM, w.Capacity))
	}
}

// TryCheck reserves a pending API directly. A paid trial never joins a
// business queue or falls through to another replica of the selected model.
func (p *Pool) TryCheck(id string, version uint64) (release func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	if w == nil || w.Kind != API || !w.Pending || w.Version != version || w.Busy || w.testing {
		return nil
	}
	s := p.seats[w.Seat]
	now := time.Now()
	if s.Active >= s.Capacity || now.Before(w.limitedUntil) {
		return nil
	}
	if limiter := p.rates[id]; limiter != nil && (limiter.TokensAt(now) < float64(w.reserved+1) || !limiter.AllowN(now, 1)) {
		return nil
	}
	s.Active++
	w.Active++
	w.Busy, w.testing = w.Active >= w.Capacity, true
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		s.Active--
		w.Active--
		w.Busy, w.testing = w.Active >= w.Capacity, false
		p.dispatch()
	}
}

// RecordCheckLimit applies vendor backpressure before publishing the trial's
// next revision. A late reply cannot throttle a replacement credential.
func (p *Pool) RecordCheckLimit(id string, version uint64, err error) {
	var limit *turn.RateLimit
	if !errors.As(err, &limit) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if w := p.workers[id]; w != nil && w.testing && w.Version == version {
		w.recordAPI(limit, time.Now())
	}
}
