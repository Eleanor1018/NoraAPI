package gateway

import (
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

// Store overrides separately from credentials. Policy changes do not rotate
// connections, re-enable drafts, or reset active leases and rate limits.
func (g *Gateway) setScheduling(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Priority *int `json:"priority"`
		Weight   *int `json:"weight"`
		Reserve  *int `json:"reserve_percent"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Priority == nil || in.Weight == nil || in.Reserve == nil {
		reject(w, 400)
		return
	}
	policy := scheduler.Policy{Priority: *in.Priority, Weight: *in.Weight, ReservePercent: *in.Reserve}
	status := g.change(r, func(next *overlay) (func(), int) {
		old, mode, ok := g.pool.Policy(id)
		if !ok {
			return nil, 404
		}
		if !policy.Valid(mode) {
			return nil, 400
		}
		if old == policy {
			return nil, 204
		}
		if policy == (scheduler.Policy{Weight: 1}) {
			delete(next.Scheduling, id)
		} else {
			if next.Scheduling == nil {
				next.Scheduling = make(map[string]scheduler.Policy)
			}
			next.Scheduling[id] = policy
		}
		return func() { g.pool.SetPolicy(id, policy) }, 204
	})
	if status != 204 {
		reject(w, status)
		return
	}
	w.WriteHeader(status)
}
