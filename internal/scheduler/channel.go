package scheduler

import (
	"slices"

	"golang.org/x/time/rate"
)

func (w *Worker) models() []string {
	if len(w.Models) == 0 {
		return []string{w.Model}
	}
	return w.Models
}

// ReplaceAPI changes a validated connection in place. Old leases still own
// their slots, including when capacity shrinks. Neither a model edit nor a
// disable/enable cycle refills the connection's token bucket.
func (p *Pool) ReplaceAPI(spec Worker) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[spec.ID]
	if !w.Pending {
		for _, model := range w.models() {
			r := route{w.Seat, model}
			peers := slices.DeleteFunc(p.routes[r], func(other *Worker) bool { return other == w })
			if len(peers) == 0 {
				delete(p.routes, r)
			} else {
				p.routes[r] = peers
			}
		}
	}
	w.Provider, w.Protocol = spec.Provider, spec.Protocol
	w.Model, w.Models, w.Version = spec.Model, spec.Models, spec.Version
	w.Pending, w.Capacity, w.RPM = spec.Pending, spec.Capacity, spec.RPM
	w.Busy = w.Active >= w.Capacity
	if w.RPM == 0 {
		delete(p.rates, w.ID)
	} else if limiter := p.rates[w.ID]; limiter != nil {
		limiter.SetLimit(rate.Limit(w.RPM) / 60)
		limiter.SetBurst(min(w.RPM, w.Capacity))
	} else {
		p.rates[w.ID] = rate.NewLimiter(rate.Limit(w.RPM)/60, min(w.RPM, w.Capacity))
	}
	if !w.Pending {
		p.addRoute(w)
	}
	p.dispatch()
}
