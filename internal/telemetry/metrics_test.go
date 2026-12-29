package telemetry

import (
	"math"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestMetricsBoundaries(t *testing.T) {
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for span, n := range map[time.Duration]int{15 * time.Minute: 30, time.Hour: 30, 24 * time.Hour: 24} {
		start := end.Add(-span)
		step := span / time.Duration(n)
		h := NewHistory(8)
		empty := h.Metrics(end, span)
		if len(empty.Buckets) != n || empty.Summary.Requests != 0 || empty.ByModel == nil || empty.Reasons == nil || empty.Duration.P95MS != nil {
			t.Fatal("empty series must have buckets and no latencies")
		}
		// Insertion order is completion order, which can differ from start order.
		for _, ts := range []time.Time{end, end.Add(-1), start.Add(-1), start.Add(step), start, start.Add(step - 1)} {
			h.Add(Record{StartedAt: ts, Outcome: Completed})
		}
		m := h.Metrics(end, span)
		if m.Summary.Requests != 4 || m.Buckets[0].Completed != 2 || m.Buckets[1].Completed != 1 || !m.Buckets[1].Start.Equal(start.Add(step)) || m.Buckets[n-1].Completed != 1 {
			t.Fatalf("wrong boundaries for %v", span)
		}
	}
}

func TestMetricsArbitrarySpans(t *testing.T) {
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, span := range []time.Duration{MinMetricsWindow, 59 * time.Nanosecond, 17*time.Minute + 2*time.Second, 30*24*time.Hour + 1, math.MaxInt64} {
		h := NewHistory(64)
		series := h.Metrics(end, span)
		if len(series.Buckets) != 30 || !series.Buckets[0].Start.Equal(end.Add(-span)) {
			t.Fatalf("invalid window for %s", span)
		}
		next := end
		for i := len(series.Buckets) - 1; i >= 0; i-- {
			start := series.Buckets[i].Start
			if width := next.Sub(start); width < span/30 || width > span/30+1 {
				t.Fatalf("unbalanced buckets for %s: %s", span, width)
			}
			for _, ts := range []time.Time{start, next.Add(-1)} {
				h.Add(Record{StartedAt: ts, Outcome: Completed})
			}
			next = start
		}
		h.Add(Record{StartedAt: next.Add(-1), Outcome: Completed})
		h.Add(Record{StartedAt: end, Outcome: Completed})
		m := h.Metrics(end, span)
		if m.Summary.Completed != 60 {
			t.Fatalf("incorrect range for %s: %d requests", span, m.Summary.Completed)
		}
		for i, b := range m.Buckets {
			if b.Completed != 2 {
				t.Fatalf("%s: bucket %d has %d requests", span, i, b.Completed)
			}
		}
	}
}

func TestMetricsNearestRankAndCoverage(t *testing.T) {
	end := time.Now()
	h := NewHistory(201)
	// Even the slowest calls count. A 100-row page would miss half the samples.
	for i := 200; i > 0; i-- {
		r := Record{StartedAt: end.Add(-time.Second), Backend: "b", Model: "m", DurationMS: int64(i), QueueMS: 0, Outcome: Completed, Affinity: i%2 == 0}
		if i == 1 {
			r.FirstMS = i64(0)
			r.Usage.Total = i64(0)
		}
		h.Add(r)
	}
	m := h.Metrics(end, time.Hour)
	if m.Limited || m.Dispatched != 200 || m.AffinityHits != 100 || m.Queue.Samples != 200 || m.Summary.KnownUsage != 1 {
		t.Fatal("wrong coverage")
	}
	if !reflect.DeepEqual(m.Duration, Latency{200, i64(100), i64(190), i64(198)}) || !reflect.DeepEqual(m.First, Latency{1, i64(0), i64(0), i64(0)}) {
		t.Fatal("wrong nearest rank or observed zero lost")
	}
	if *m.Buckets[29].P95MS != 190 || *m.Buckets[29].FirstP95MS != 0 || m.Buckets[28].P95MS != nil {
		t.Fatal("wrong bucket latency")
	}
}

func TestFirstPercentilesAcrossPagesAndModels(t *testing.T) {
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	start := end.Add(-time.Hour)
	h := NewHistory(32)
	for i := 19; i >= 0; i-- {
		model := "a"
		if i >= 10 {
			model = "b"
		}
		h.Add(Record{StartedAt: start, Model: model, Outcome: Failed, FirstMS: i64(int64(i))})
	}
	h.Add(Record{StartedAt: start, Model: "a", Outcome: Completed})
	h.Add(Record{StartedAt: end, Model: "b", FirstMS: i64(1000)})

	m := h.Metrics(end, time.Hour)
	p := h.Query(Filter{Since: start, Until: end, Offset: 21, Limit: 1})
	if len(p.Items) != 0 || !reflect.DeepEqual(m.Summary, p.Summary) || !reflect.DeepEqual(m.ByModel, p.ByModel) {
		t.Fatal("summary and model percentiles must cover the same time window independent of pagination")
	}
	if !reflect.DeepEqual(m.First, Latency{20, i64(9), i64(18), i64(19)}) || len(m.ByModel) != 2 {
		t.Fatalf("unexpected first-output distribution: %+v", m.First)
	}
	check := func(s Summary, p50, p95 int64) {
		t.Helper()
		if s.FirstP50MS == nil || *s.FirstP50MS != p50 || s.FirstP95MS == nil || *s.FirstP95MS != p95 {
			t.Fatalf("want first P50/P95 = %d/%d, got %+v", p50, p95, s)
		}
	}
	check(m.Summary, 9, 18)
	check(m.ByModel[0].Summary, 4, 9)
	check(m.ByModel[1].Summary, 14, 19)
}

func TestOutputTPSUsesOnlyValidCompleteStreams(t *testing.T) {
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	h := NewHistory(32)
	r := Record{
		StartedAt: end.Add(-time.Minute), Model: "a", Stream: true, Outcome: Completed, Transport: "complete",
		FirstMS: i64(0), DurationMS: 500, Usage: Usage{Output: i64(6)},
	}
	h.Add(r)
	r.Model, r.FirstMS, r.DurationMS, r.Usage.Output = "b", i64(500), 2000, i64(31)
	h.Add(r)

	r.Model = "invalid"
	for _, alter := range []func(*Record){
		func(r *Record) { r.Stream = false },
		func(r *Record) { r.Outcome = Failed },
		func(r *Record) { r.Transport = "cancelled" },
		func(r *Record) { r.Transport = "" },
		func(r *Record) { r.FirstMS = nil },
		func(r *Record) { r.FirstMS = i64(-1) },
		func(r *Record) { r.DurationMS = *r.FirstMS },
		func(r *Record) { r.DurationMS = *r.FirstMS - 1 },
		func(r *Record) { r.Usage.Output = nil },
		func(r *Record) { r.Usage.Output = i64(1) },
		func(r *Record) { r.Usage.Output = i64(0) },
	} {
		bad := r
		alter(&bad)
		h.Add(bad)
	}

	m := h.Metrics(end, time.Hour)
	p := h.Query(Filter{Since: end.Add(-time.Hour), Until: end, Limit: 1})
	if len(m.ByModel) != 3 || !reflect.DeepEqual(m.Summary, p.Summary) || !reflect.DeepEqual(m.ByModel, p.ByModel) {
		t.Fatal("metrics and paginated usage log diverged")
	}
	// (5 + 30) tokens over (0.5 + 1.5) seconds.
	if m.Summary.TPSSamples != 2 || m.Summary.OutputTPS == nil || *m.Summary.OutputTPS != 17.5 {
		t.Fatalf("wrong weighted output rate: %+v", m.Summary)
	}
	invalid, a, b := m.ByModel[0], m.ByModel[1], m.ByModel[2]
	if invalid.TPSSamples != 0 || invalid.OutputTPS != nil ||
		a.TPSSamples != 1 || a.OutputTPS == nil || *a.OutputTPS != 10 ||
		b.TPSSamples != 1 || b.OutputTPS == nil || *b.OutputTPS != 20 {
		t.Fatalf("wrong output rates by model: %+v", m.ByModel)
	}
}

func TestOutputTPSBeyondUint64(t *testing.T) {
	h := NewHistory(8)
	for range 8 {
		h.Add(Record{
			Stream: true, Outcome: Completed, Transport: "complete", FirstMS: i64(0),
			DurationMS: 1 << 62, Usage: Usage{Output: i64(1<<61 + 1)},
		})
	}
	s := h.Query(Filter{}).Summary
	if s.TPSSamples != 8 || s.OutputTPS == nil || *s.OutputTPS != 500 {
		t.Fatalf("overflow in accumulated output or elapsed time: %+v", s)
	}
}

func TestMetricsOverwriteAndConsistency(t *testing.T) {
	end := time.Now()
	h := NewHistory(5)
	for _, r := range []Record{
		{Model: "evicted", Outcome: Completed},
		{Model: "a", Outcome: Completed, Backend: "b", Usage: Usage{Total: i64(math.MaxInt64)}},
		{Outcome: Rejected, Reason: "queue_full", QueueMS: 999},
		{Model: "b", Outcome: Cancelled, Reason: "cancelled"},
		{Model: "b", Outcome: Incomplete, Reason: "missing_terminal", Backend: "b"},
		{Model: "a", Outcome: Failed, Reason: "cancelled", Backend: "b", Usage: Usage{Total: i64(1)}},
	} {
		r.StartedAt = end.Add(-time.Second)
		h.Add(r)
	}
	m := h.Metrics(end, time.Hour)
	p := h.Query(Filter{Since: end.Add(-time.Hour), Until: end, Limit: 1})
	if !reflect.DeepEqual(m.Summary, p.Summary) || !reflect.DeepEqual(m.ByModel, p.ByModel) || m.Buckets[29].TotalTokens != math.MaxInt64 {
		t.Fatal("log and dashboard diverge")
	}
	if !m.Limited || m.Capacity != 5 || m.Queue.Samples != 3 || *m.Queue.P95MS != 0 || m.First.P95MS != nil {
		t.Fatal("incorrect coverage after overwriting oldest record")
	}
	want := []ReasonCount{{"cancelled", 2}, {"missing_terminal", 1}, {"queue_full", 1}}
	if !reflect.DeepEqual(m.Reasons, want) {
		t.Errorf("reasons: %v", m.Reasons)
	}
}

func TestMetricsConcurrentSnapshot(t *testing.T) {
	end := time.Now()
	h := NewHistory(64)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				h.Add(Record{StartedAt: end.Add(-time.Minute), Outcome: Completed, Backend: "b"})
				m := h.Metrics(end, time.Hour)
				if m.Dispatched != m.Summary.Requests || m.Dispatched != m.Buckets[29].Completed || m.Limited != (m.Dispatched == 64) {
					t.Error("inconsistent snapshot")
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestMetricsRetentionIsWindowSpecific(t *testing.T) {
	now := time.Now()
	h := NewHistory(2)
	h.Add(Record{StartedAt: now.Add(-2 * time.Hour), Outcome: Completed})
	h.Add(Record{StartedAt: now.Add(-time.Hour), Outcome: Completed})
	if h.Metrics(now, 15*time.Minute).Limited || !h.Metrics(now, 24*time.Hour).Limited {
		t.Fatal("retention should warn only when older completions may fall in the window")
	}
}

func TestMetricsThroughputAcrossWindows(t *testing.T) {
	end := time.Now()
	h := NewHistory(10)
	for _, age := range []time.Duration{time.Minute, time.Minute + 1, time.Second, 0} {
		h.Add(Record{StartedAt: end.Add(-age), Outcome: Completed, Usage: Usage{Total: i64(10)}})
	}
	for _, span := range []time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour} {
		m := h.Metrics(end, span)
		if m.Summary.Requests != 3 || m.LastMinute.Requests != 2 || m.LastMinute.TotalTokens != 20 {
			t.Fatalf("incorrect last minute totals for %s", span)
		}
	}
}

// Admission failures belong in traffic and outcome counts, not execution latency.
func TestMetricsDispatchedLatency(t *testing.T) {
	end := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	start := end.Add(-time.Minute)
	h := NewHistory(110)
	for range 95 {
		h.Add(Record{StartedAt: start, Outcome: Rejected, Reason: "queue_full"})
	}
	h.Add(Record{StartedAt: start, Outcome: Rejected, Backend: "api", DurationMS: 8000})
	h.Add(Record{StartedAt: start, Outcome: Cancelled, DurationMS: 9000})
	m := h.Metrics(end, time.Hour)
	if m.Duration.Samples != 0 || m.Duration.P95MS != nil || m.Buckets[29].P95MS != nil {
		t.Fatal("a rejected or undispatched request contributed latency")
	}
	for _, outcome := range []string{Completed, Failed, Cancelled, Incomplete, Completed} {
		h.Add(Record{StartedAt: start, Outcome: outcome, Backend: "api", DurationMS: 5500})
	}
	m = h.Metrics(end, time.Hour)
	if m.Duration.Samples != 5 || *m.Duration.P50MS != 5500 || *m.Duration.P95MS != 5500 || *m.Buckets[29].P95MS != 5500 {
		t.Fatalf("unexpected execution latency: %+v", m.Duration)
	}
	if m.Summary.Requests != 102 || m.Buckets[29].Rejected != 96 || m.Dispatched != 6 || m.Queue.Samples != 6 {
		t.Fatal("latency filtering changed traffic or queue samples")
	}
}

func TestMetricsLastMinuteLongStreamsAndTokenCoverage(t *testing.T) {
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	h := NewHistory(128)
	for i := range 60 {
		r := Record{
			StartedAt:  end.Add(-135*time.Second + time.Duration(i)*time.Second),
			Stream:     true,
			Backend:    "api",
			DurationMS: 75_000,
			Outcome:    Completed,
		}
		switch i % 3 {
		case 0:
			r.Usage = Usage{Input: i64(60), Output: i64(40), Cached: i64(10), Total: i64(100)}
		case 1:
			r.Usage = Usage{Total: i64(0)}
		}
		h.Add(r)
	}

	cacheRatio := 1.0 / 6
	want := Summary{
		Requests:      60,
		Completed:     60,
		KnownUsage:    40,
		KnownInput:    20,
		KnownOutput:   20,
		KnownCached:   20,
		InputTokens:   1200,
		OutputTokens:  800,
		CachedTokens:  200,
		CacheSamples:  20,
		CacheHitRatio: &cacheRatio,
		TotalTokens:   2000,
		AvgDurationMS: 75_000,
	}
	for _, span := range []time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour} {
		m := h.Metrics(end, span)
		if !reflect.DeepEqual(m.LastMinute, want) {
			t.Fatalf("span %s: last_minute = %+v, want %+v", span, m.LastMinute, want)
		}
		if !reflect.DeepEqual(m.Summary, want) {
			t.Fatalf("span %s: summary = %+v, want %+v", span, m.Summary, want)
		}
	}
}

func TestMetricsLastMinuteCrossesWindowAndCutoffs(t *testing.T) {
	end := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	h := NewHistory(16)
	// Every stream began before the 15-minute dashboard window.
	for i, age := range []time.Duration{time.Minute + 1, time.Minute, 1, 0, -1} {
		h.Add(Record{
			StartedAt: end.Add(-16*time.Minute - age), DurationMS: (16 * time.Minute).Milliseconds(),
			Backend: "api", Stream: true, Outcome: Completed, Usage: Usage{Total: i64(1 << i)},
		})
	}
	for _, span := range []time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour} {
		m := h.Metrics(end, span)
		if m.LastMinute.Requests != 2 || m.LastMinute.TotalTokens != 6 {
			t.Fatalf("wrong completion cutoffs for %s: %+v", span, m.LastMinute)
		}
		if span == 15*time.Minute && (m.Summary.Requests != 0 || m.Dispatched != 0 || len(m.ByModel) > 0) {
			t.Fatal("throughput leaked into historical aggregates")
		}
	}
}

func TestEmptyCompletionCountsUsageWithoutFirstContentOrFailure(t *testing.T) {
	end := time.Now()
	h := NewHistory(2)
	h.Add(Record{
		StartedAt: end.Add(-time.Second), Provider: "codex", Stream: true,
		Outcome: Completed, Transport: "complete", Reason: "empty_output", DurationMS: 200,
		Usage: Usage{Input: i64(10), Cached: i64(8), Output: i64(3), Total: i64(13)},
	})
	m := h.Metrics(end, time.Hour)
	if m.Summary.Completed != 1 || m.Summary.KnownUsage != 1 || len(m.Reasons) != 0 {
		t.Fatalf("empty completion counted as failure or lost usage: %+v", m.Summary)
	}
	if m.First.Samples != 0 || m.Summary.TPSSamples != 0 || m.First.P95MS != nil {
		t.Fatal("empty response must not supply a latency or output rate")
	}
}
