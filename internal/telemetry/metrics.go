package telemetry

import (
	"cmp"
	"slices"
	"time"
)

// Latency summarizes sample count and nearest-rank percentiles in milliseconds.
type Latency struct {
	Samples int    `json:"samples"`
	P50MS   *int64 `json:"p50_ms"`
	P95MS   *int64 `json:"p95_ms"`
	P99MS   *int64 `json:"p99_ms"`
}

// MetricBucket summarizes finished requests in a single time bucket.
type MetricBucket struct {
	Start       time.Time `json:"start"`
	Requests    int       `json:"requests"`
	Completed   int       `json:"completed"`
	Failed      int       `json:"failed"`
	Rejected    int       `json:"rejected"`
	Incomplete  int       `json:"incomplete"`
	Cancelled   int       `json:"cancelled"`
	TotalTokens int64     `json:"total_tokens"`
	KnownUsage  int       `json:"known_usage"`
	P95MS       *int64    `json:"p95_ms"`
	FirstP95MS  *int64    `json:"first_p95_ms"`
}

// ReasonCount records how many non-completed requests ended with a given reason.
type ReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Metrics groups by start time, except LastMinute which tracks completions.
type Metrics struct {
	Since        time.Time      `json:"since"`
	Until        time.Time      `json:"until"`
	Capacity     int            `json:"capacity"`
	Limited      bool           `json:"limited"`
	Summary      Summary        `json:"summary"`
	LastMinute   Summary        `json:"last_minute"`
	ByModel      []ModelSummary `json:"by_model"`
	Buckets      []MetricBucket `json:"buckets"`
	Duration     Latency        `json:"duration"`
	First        Latency        `json:"first"`
	Queue        Latency        `json:"queue"`
	Reasons      []ReasonCount  `json:"reasons"`
	Dispatched   int            `json:"dispatched"`
	AffinityHits int            `json:"affinity_hits"`
}

type bucketAcc struct {
	acc       summaryAcc
	durations []int64
	firsts    []int64
}

// Keep the number of samples independent of the selected time range.
const metricBuckets = 30

// MinMetricsWindow ensures every bucket has at least one distinct instant.
const MinMetricsWindow = metricBuckets * time.Nanosecond

// Metrics takes one snapshot, then groups and sorts outside the writer lock.
func (h *History) Metrics(until time.Time, window time.Duration) Metrics {
	var records []Record
	var capacity int
	if h != nil {
		records = h.snapshot()
		capacity = len(h.buf) // immutable after construction
	}

	numBuckets := metricBuckets
	if window == 24*time.Hour {
		numBuckets = 24
	}
	if window < MinMetricsWindow {
		return Metrics{Since: until, Until: until, Capacity: capacity, ByModel: []ModelSummary{}, Buckets: []MetricBucket{}, Reasons: []ReasonCount{}}
	}
	since := until.Add(-window)
	// Records are journaled at completion, not sorted by StartedAt. If the
	// oldest retained completion predates the window, earlier completions
	// cannot belong to it, even when the ring has long been full.
	limited := false
	if capacity > 0 && len(records) == capacity {
		first := records[0]
		cutoff := first.StartedAt.Add(time.Duration(first.DurationMS)*time.Millisecond + time.Millisecond)
		limited = cutoff.After(since)
	}
	// Give the first few buckets one extra nanosecond each. Multiplying
	// elapsed time by the bucket count could overflow on long ranges.
	width := window / time.Duration(numBuckets)
	extra := window % time.Duration(numBuckets)
	split := extra * (width + 1)
	bucketAccs := make([]bucketAcc, numBuckets)
	minuteStart := until.Add(-time.Minute)
	var overall, lastMinute summaryAcc
	byModelAcc := make(modelAcc)
	reasonCounts := make(map[string]int)

	var durations []int64
	var firsts []int64
	var queues []int64

	affinityHits := 0

	for i := range records {
		r := &records[i]
		// Throughput counts requests ending in [until-60s, until), even if
		// they started before the historical window.
		endedAt := r.StartedAt.Add(time.Duration(r.DurationMS) * time.Millisecond)
		if !endedAt.Before(minuteStart) && endedAt.Before(until) {
			lastMinute.add(r)
		}
		if r.StartedAt.Before(since) || !r.StartedAt.Before(until) {
			continue
		}

		overall.add(r)
		byModelAcc.add(r)
		if r.Backend != "" {
			queues = append(queues, r.QueueMS)
			if r.Affinity {
				affinityHits++
			}
		}

		if r.Outcome != Completed {
			reason := r.Reason
			if reason == "" {
				reason = r.Outcome
			}
			reasonCounts[reason]++
		}

		elapsed := r.StartedAt.Sub(since)
		var idx time.Duration
		if elapsed < split {
			idx = elapsed / (width + 1)
		} else {
			idx = (elapsed - extra) / width
		}
		b := &bucketAccs[idx]
		b.acc.add(r)
		// A quick rejection should not make a slow upstream look healthy.
		if r.Backend != "" && r.Outcome != Rejected {
			durations = append(durations, r.DurationMS)
			b.durations = append(b.durations, r.DurationMS)
		}
		if r.FirstMS != nil {
			firsts = append(firsts, *r.FirstMS)
			b.firsts = append(b.firsts, *r.FirstMS)
		}
	}

	reasons := make([]ReasonCount, 0, len(reasonCounts))
	for reason, count := range reasonCounts {
		reasons = append(reasons, ReasonCount{
			Reason: reason,
			Count:  count,
		})
	}
	slices.SortFunc(reasons, func(a, b ReasonCount) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.Reason, b.Reason)
	})

	buckets := make([]MetricBucket, numBuckets)
	for i := range buckets {
		b := &bucketAccs[i]
		s := b.acc.summary
		buckets[i] = MetricBucket{
			Start:       since.Add(time.Duration(i)*width + min(time.Duration(i), extra)),
			Requests:    s.Requests,
			Completed:   s.Completed,
			Failed:      s.Failed,
			Rejected:    s.Rejected,
			Incomplete:  s.Incomplete,
			Cancelled:   s.Cancelled,
			TotalTokens: s.TotalTokens,
			KnownUsage:  s.KnownUsage,
			P95MS:       computeLatency(b.durations).P95MS,
			FirstP95MS:  computeLatency(b.firsts).P95MS,
		}
	}

	return Metrics{
		Since:        since,
		Until:        until,
		Capacity:     capacity,
		Limited:      limited,
		Summary:      overall.finish(),
		LastMinute:   lastMinute.finish(),
		ByModel:      byModelAcc.finish(),
		Buckets:      buckets,
		Duration:     computeLatency(durations),
		First:        computeLatency(firsts),
		Queue:        computeLatency(queues),
		Reasons:      reasons,
		Dispatched:   len(queues),
		AffinityHits: affinityHits,
	}
}

// Rank is ceil(n*p/100). An observed zero is distinct from a missing sample.
func computeLatency(samples []int64) Latency {
	n := len(samples)
	if n == 0 {
		return Latency{}
	}
	slices.Sort(samples)
	rank := func(p int) *int64 {
		v := samples[(n*p-1)/100]
		return &v
	}
	return Latency{Samples: n, P50MS: rank(50), P95MS: rank(95), P99MS: rank(99)}
}
