package scheduler

import (
	"math"
	"slices"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// Workload contains only bounded categories supplied by the gateway. An
// empty protocol opts out of both comparison and sampling.
type Workload struct {
	Protocol      string
	Options       [32]byte
	Stream, Tools bool
	Size          uint8
}

type series struct {
	binding
	model string
	Workload
}

const sampleLifetime = 5 * time.Minute

type firstContent struct {
	at time.Time
	ms int64
}

type recent [5]firstContent

func (r *recent) median(now time.Time) (int64, bool) {
	var buf [len(r)]int64
	values := buf[:0]
	for _, sample := range r {
		if !sample.at.IsZero() && now.Sub(sample.at) <= sampleLifetime {
			values = append(values, sample.ms)
		}
	}
	if len(values) < 3 {
		return 0, false
	}
	slices.Sort(values)
	return values[(len(values)-1)/2], true
}

// FirstMS includes admission and queueing. Measure from lease dispatch to
// first content and age samples from that event, even for a long stream.
// Cached follow-ups and tool replies are not evidence about new sessions.
func (p *Pool) observeFirst(t *ticket, rec *telemetry.Record, dispatched time.Time) {
	if t.workload.Protocol == "" || t.worker.AuthMode != account.Subscription || t.affinity || t.reply != nil ||
		rec.FirstMS == nil || rec.StartedAt.IsZero() || rec.Stream != t.workload.Stream ||
		rec.Protocol != t.workload.Protocol || rec.Transport != "complete" || rec.Status != 200 {
		return
	}
	ms := *rec.FirstMS - dispatched.Sub(rec.StartedAt).Milliseconds()
	at := rec.StartedAt.Add(time.Duration(*rec.FirstMS) * time.Millisecond)
	if age := time.Since(at); ms < 0 || age < 0 || age > sampleLifetime {
		return
	}
	key := series{binding{t.worker, t.registration}, t.model, t.workload}
	samples, ok := p.latency.Get(key)
	if !ok {
		samples = new(recent)
		p.latency.Add(key, samples)
	}
	copy(samples[1:], samples[:len(samples)-1])
	samples[0] = firstContent{at, ms}
}

// Only break an otherwise unweighted tie between eligible subscriptions.
// Require a clear winner over the runner-up (at least 100 ms and 20%)
// and comparable evidence on every peer before overriding load balancing.
func (p *Pool) fastest(t *ticket, peers []*Worker, now time.Time) *Worker {
	if len(peers) < 2 || t.workload.Protocol == "" {
		return nil
	}
	var best *Worker
	first, second := int64(math.MaxInt64), int64(math.MaxInt64)
	for _, w := range peers {
		if w.AuthMode != account.Subscription || w.Scheduling.Weight != 1 {
			return nil
		}
		samples, ok := p.latency.Peek(series{binding{w, w.registered}, t.model, t.workload})
		if !ok {
			return nil
		}
		ms, ok := samples.median(now)
		if !ok {
			return nil
		}
		if ms < first {
			best, first, second = w, ms, first
		} else {
			second = min(second, ms)
		}
	}
	if second-first < max(100, second/5) {
		return nil
	}
	return best
}
