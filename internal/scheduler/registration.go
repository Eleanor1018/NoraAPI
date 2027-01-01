package scheduler

import (
	"maps"
	"slices"
	"time"
)

// The gateway serializes registration edits with drain changes. A drained
// instance cannot acquire a new lease while the storage commit is in flight.
func (p *Pool) CanChangeRunner(id string, revision uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	return w != nil && revision != 0 && w.RunnerRevision == revision && w.ModelChecks != nil && w.Draining && w.Active == 0
}

// ChangeRunner publishes an already committed registration or retires it.
// Keep instance policy, drain state and counters. Never reuse the old login
// snapshot or affinity. A surviving grant keeps its prior model restriction.
func (p *Pool) ChangeRunner(id string, next *Worker) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[id]
	p.removeRoutes(w)
	p.revision++
	if next == nil {
		for _, t := range p.queue {
			// An edit may already have withdrawn the ticket's original model.
			// Fence the instance ID across any later registration on this seat.
			if t.seat == w.Seat && !slices.Contains(t.retired, id) {
				t.retired = append(t.retired, id)
			}
		}
		delete(p.workers, id)
	} else {
		w.Model, w.Models = next.Model, slices.Clone(next.Models)
		w.ClaudeSDK, w.AntigravityMCP = next.ClaudeSDK, next.AntigravityMCP
		w.RunnerRevision = next.RunnerRevision
		w.registered, w.replaced = p.revision, true
		w.Account, w.LastSeen = nil, nil
		w.Healthy, w.Online = false, false
		w.unavailableUntil, w.limitedUntil, w.waitingUntil = time.Time{}, time.Time{}, time.Time{}
		w.ModelChecks = maps.Clone(w.ModelChecks)
		maps.DeleteFunc(w.ModelChecks, func(m string, _ ModelCheck) bool { return !slices.Contains(w.models(), m) })
		p.addRoute(w)
	}
	p.dispatch()
}
