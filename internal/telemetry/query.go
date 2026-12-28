package telemetry

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
	"time"
)

const (
	defaultQueryLimit = 25
	maxQueryLimit     = 100
)

// Filter selects records for History.Query. Zero-valued fields are ignored.
type Filter struct {
	Seat      string
	Model     string
	Backend   string
	Protocol  string
	Outcome   string
	RequestID string
	KeyID     string
	Since     time.Time
	Until     time.Time
	Limit     int
	Offset    int
}

// Page holds paginated records alongside summaries across all matching records.
type Page struct {
	Items   []Record       `json:"items"`
	Total   int            `json:"total"`
	Summary Summary        `json:"summary"`
	ByModel []ModelSummary `json:"by_model"`
}

// Summary aggregates outcomes, reported usage and performance for matching requests.
type Summary struct {
	Requests      int      `json:"requests"`
	Completed     int      `json:"completed"`
	Failed        int      `json:"failed"`
	Incomplete    int      `json:"incomplete"`
	Cancelled     int      `json:"cancelled"`
	Rejected      int      `json:"rejected"`
	KnownUsage    int      `json:"known_usage"`
	KnownInput    int      `json:"known_input"`
	KnownOutput   int      `json:"known_output"`
	KnownCached   int      `json:"known_cached"`
	InputTokens   int64    `json:"input_tokens"`
	OutputTokens  int64    `json:"output_tokens"`
	CachedTokens  int64    `json:"cached_tokens"`
	TotalTokens   int64    `json:"total_tokens"`
	CacheHitRatio *float64 `json:"cache_hit_ratio"`
	CacheSamples  int      `json:"cache_samples"`
	AvgDurationMS int64    `json:"avg_duration_ms"`
	AvgFirstMS    *int64   `json:"avg_first_ms"`
	FirstP50MS    *int64   `json:"first_p50_ms"`
	FirstP95MS    *int64   `json:"first_p95_ms"`
	OutputTPS     *float64 `json:"output_tps"`
	TPSSamples    int      `json:"tps_samples"`
}

// ModelSummary flattens Summary fields alongside the public model name.
type ModelSummary struct {
	Model string `json:"model"`
	Summary
}

func emptyPage() Page {
	return Page{
		Items:   []Record{},
		ByModel: []ModelSummary{},
	}
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultQueryLimit
	}
	if limit > maxQueryLimit {
		return maxQueryLimit
	}
	return limit
}

// queryRecords scans records in reverse (newest inserted first), returning
// paginated items and aggregates across all matching records.
func queryRecords(records []Record, f Filter) Page {
	if len(records) == 0 {
		return emptyPage()
	}

	limit := clampLimit(f.Limit)
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	capItems := 0
	if offset < len(records) {
		capItems = min(limit, len(records)-offset)
	}
	items := make([]Record, 0, capItems)

	var overall summaryAcc
	byModelAcc := make(modelAcc)

	matched := 0
	for i := len(records) - 1; i >= 0; i-- {
		r := &records[i]
		if !matchesFilter(r, &f) {
			continue
		}
		if matched >= offset && len(items) < limit {
			items = append(items, cloneRecord(*r))
		}
		matched++

		overall.add(r)
		byModelAcc.add(r)
	}

	summary, _ := overall.finish()
	return Page{
		Items:   items,
		Total:   summary.Requests,
		Summary: summary,
		ByModel: byModelAcc.finish(),
	}
}

func matchesFilter(r *Record, f *Filter) bool {
	if f.Seat != "" && r.Seat != f.Seat {
		return false
	}
	if f.Model != "" && r.Model != f.Model {
		return false
	}
	if f.Backend != "" && r.Backend != f.Backend {
		return false
	}
	if f.Protocol != "" && r.Protocol != f.Protocol {
		return false
	}
	if f.Outcome != "" && r.Outcome != f.Outcome {
		return false
	}
	if f.RequestID != "" && r.ID != f.RequestID {
		return false
	}
	if f.KeyID != "" && r.KeyID != f.KeyID {
		return false
	}
	if !f.Since.IsZero() && r.StartedAt.Before(f.Since) {
		return false
	}
	if !f.Until.IsZero() && !r.StartedAt.Before(f.Until) {
		return false
	}
	return true
}

type summaryAcc struct {
	summary      Summary
	durSum       sum128
	firstSum     sum128
	firsts       []int64
	cacheInput   sum128
	cacheHits    sum128
	streamTokens sum128
	streamMS     sum128
}

func (a *summaryAcc) add(r *Record) {
	a.summary.Requests++
	switch r.Outcome {
	case Completed:
		a.summary.Completed++
	case Failed:
		a.summary.Failed++
	case Incomplete:
		a.summary.Incomplete++
	case Cancelled:
		a.summary.Cancelled++
	case Rejected:
		a.summary.Rejected++
	}

	if r.Usage.Input != nil {
		a.summary.KnownInput++
		a.summary.InputTokens = addInt64Saturating(a.summary.InputTokens, *r.Usage.Input)
	}
	if r.Usage.Output != nil {
		a.summary.KnownOutput++
		a.summary.OutputTokens = addInt64Saturating(a.summary.OutputTokens, *r.Usage.Output)
	}
	if r.Usage.Cached != nil {
		a.summary.KnownCached++
		a.summary.CachedTokens = addInt64Saturating(a.summary.CachedTokens, *r.Usage.Cached)
	}
	if r.Usage.Total != nil {
		a.summary.KnownUsage++
		a.summary.TotalTokens = addInt64Saturating(a.summary.TotalTokens, *r.Usage.Total)
	}

	// Public totals saturate and may include different sets of requests.
	// Use exact paired counts for a token-weighted cache hit ratio.
	input, cached := r.Usage.Input, r.Usage.Cached
	if input != nil && cached != nil && *input > 0 && *cached >= 0 && *cached <= *input {
		a.cacheInput.add(*input)
		a.cacheHits.add(*cached)
		a.summary.CacheSamples++
	}

	// A model may finish even if the client disconnects. Measure only
	// complete streams and exclude the first token and its wait time.
	output, first := r.Usage.Output, r.FirstMS
	if r.Stream && r.Outcome == Completed && r.Transport == "complete" &&
		output != nil && *output > 1 && first != nil && *first >= 0 && r.DurationMS > *first {
		a.streamTokens.add(*output - 1)
		a.streamMS.add(r.DurationMS - *first)
		a.summary.TPSSamples++
	}

	a.durSum.add(r.DurationMS)
	if r.FirstMS != nil {
		a.firstSum.add(*r.FirstMS)
		a.firsts = append(a.firsts, *r.FirstMS)
	}
}

// Return the full first-output distribution for Metrics without sorting twice.
func (a *summaryAcc) finish() (Summary, Latency) {
	s := a.summary
	if s.Requests > 0 {
		s.AvgDurationMS = a.durSum.avg(s.Requests)
	}
	first := computeLatency(a.firsts)
	s.FirstP50MS, s.FirstP95MS = first.P50MS, first.P95MS
	if first.Samples > 0 {
		v := a.firstSum.avg(first.Samples)
		s.AvgFirstMS = &v
	}
	if s.CacheSamples > 0 {
		ratio := a.cacheHits.nonNegativeFloat64() / a.cacheInput.nonNegativeFloat64()
		s.CacheHitRatio = &ratio
	}
	if s.TPSSamples > 0 {
		tps := 1000 * a.streamTokens.nonNegativeFloat64() / a.streamMS.nonNegativeFloat64()
		s.OutputTPS = &tps
	}
	return s, first
}

func addInt64Saturating(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

// sum128 accumulates signed int64 values in two's complement 128-bit arithmetic
// so averages never overflow regardless of int64 input magnitude.
type sum128 struct {
	hi uint64
	lo uint64
}

func (s *sum128) add(v int64) {
	var carry uint64
	s.lo, carry = bits.Add64(s.lo, uint64(v), 0)
	var sign uint64
	if v < 0 {
		sign = ^uint64(0)
	}
	s.hi, _ = bits.Add64(s.hi, sign, carry)
}

// Rate calculations accumulate only non-negative values. Convert once at
// the end so the result doesn't depend on the order records were scanned.
func (s sum128) nonNegativeFloat64() float64 {
	return float64(s.hi)*0x1p64 + float64(s.lo)
}

func (s sum128) avg(n int) int64 {
	if n <= 0 {
		return 0
	}
	neg := int64(s.hi) < 0
	hi, lo := s.hi, s.lo
	if neg {
		var carry uint64
		lo, carry = bits.Add64(^lo, 1, 0)
		hi, _ = bits.Add64(^hi, 0, carry)
	}
	q, _ := bits.Div64(hi, lo, uint64(n))
	if neg {
		return -int64(q)
	}
	return int64(q)
}

type modelAcc map[string]*summaryAcc

func (a modelAcc) add(r *Record) {
	acc := a[r.Model]
	if acc == nil {
		acc = &summaryAcc{}
		a[r.Model] = acc
	}
	acc.add(r)
}

func (a modelAcc) finish() []ModelSummary {
	byModel := make([]ModelSummary, 0, len(a))
	for model, acc := range a {
		summary, _ := acc.finish()
		byModel = append(byModel, ModelSummary{Model: model, Summary: summary})
	}
	slices.SortFunc(byModel, func(a, b ModelSummary) int {
		if a.Requests != b.Requests {
			return cmp.Compare(b.Requests, a.Requests)
		}
		return cmp.Compare(a.Model, b.Model)
	})

	return byModel
}
