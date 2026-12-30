package scheduler

import (
	"cmp"
	"time"
)

// Registration protects affinity against a credential swap on a channel
// that retained its public ID and its in-flight capacity counters.
type binding struct {
	worker       *Worker
	registration uint64
}

// Compare the best two available tiers. A positive value favors a.
// Occupancy is a fraction, so a larger channel can absorb more work.
func compareRank(a, b *Worker, now time.Time) (int, string) {
	if low := a.inReserve(now); low != b.inReserve(now) {
		if low {
			return -1, "quota"
		}
		return 1, "quota"
	}
	if order := cmp.Compare(a.Scheduling.Priority, b.Scheduling.Priority); order != 0 {
		return order, "priority"
	}
	return cmp.Compare(int64(b.Active)*int64(a.Capacity), int64(a.Active)*int64(b.Capacity)), "load"
}

// Favor the least used replica with default settings. With explicit weights
// use smooth weighted round robin only among the currently tied replicas.
// Credits belong to a route, not the channel's other public models.
func (p *Pool) pick(r route, peers []*Worker) (*Worker, string) {
	best := peers[0]
	if len(peers) == 1 {
		return best, "only"
	}
	weighted := false
	for _, w := range peers {
		weighted = weighted || w.Scheduling.Weight != 1
		if w.Completed+w.Failed < best.Completed+best.Failed {
			best = w
		}
	}
	if !weighted {
		return best, "load"
	}
	credits := p.credits[r]
	if credits == nil {
		credits = make(map[*Worker]int64, len(peers))
		p.credits[r] = credits
	}
	total := int64(0)
	best = peers[0]
	for _, w := range peers {
		weight := int64(w.Scheduling.Weight)
		credits[w] += weight
		total += weight
		if credits[w] > credits[best] {
			best = w
		}
	}
	credits[best] -= total
	return best, "weight"
}

// Eligibility shared by replica selection and the final lease check.
// A reserved slot may itself make a worker busy.
func (w *Worker) readiness(model string, now time.Time) string {
	if w.ModelChecks[model].Blocked {
		return "blocked"
	}
	return w.baseReadiness(model, now)
}

func (w *Worker) baseReadiness(model string, now time.Time) string {
	switch {
	case w.Draining:
		return "draining"
	case w.Kind == Runner && w.Online && (!w.Healthy || !w.Account.CanDispatchModel(w.Provider, model)):
		return "blocked"
	case !w.Healthy || now.Before(w.unavailableUntil):
		return "offline"
	case now.Before(w.limitedUntil):
		return "limited"
	}
	return ""
}

// A reserved RPM token may still be returned. Only a spent one is a
// hard limit. This classification drives both queueing and explanations.
func (p *Pool) unavailable(w *Worker, model string, now time.Time) string {
	if reason := w.readiness(model, now); reason != "" {
		return reason
	}
	if w.Busy {
		return "busy"
	}
	if limiter := p.rates[w.ID]; limiter != nil {
		tokens := limiter.TokensAt(now)
		if tokens < 1 {
			return "limited"
		}
		if tokens < float64(w.reserved+1) {
			return "busy"
		}
	}
	return ""
}
