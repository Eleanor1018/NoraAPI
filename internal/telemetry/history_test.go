package telemetry

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

func i64(v int64) *int64 {
	return &v
}

func TestHistoryEmptyAndNil(t *testing.T) {
	var nilHistory *History
	nilHistory.Add(Record{ID: "ignored"})
	if p := nilHistory.Query(Filter{}); p.Items == nil || p.ByModel == nil || p.Total != 0 {
		t.Fatalf("nil history returned invalid empty page: %+v", p)
	}

	var zeroHistory History
	zeroHistory.Add(Record{ID: "ignored"})
	if p := zeroHistory.Query(Filter{}); p.Items == nil || p.ByModel == nil || p.Total != 0 {
		t.Fatalf("zero history returned invalid empty page: %+v", p)
	}

	h := NewHistory(0)
	if cap(h.buf) != DefaultHistoryCapacity {
		t.Fatalf("NewHistory(0) capacity = %d, want %d", cap(h.buf), DefaultHistoryCapacity)
	}
	if hNeg := NewHistory(-10); cap(hNeg.buf) != DefaultHistoryCapacity {
		t.Fatalf("NewHistory(-10) capacity = %d, want %d", cap(hNeg.buf), DefaultHistoryCapacity)
	}

	page := h.Query(Filter{})
	if page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("expected non-nil empty items, got %#v", page.Items)
	}
	if page.ByModel == nil || len(page.ByModel) != 0 {
		t.Fatalf("expected non-nil empty by_model, got %#v", page.ByModel)
	}
	if page.Total != 0 || page.Summary.Requests != 0 || page.Summary.AvgDurationMS != 0 || page.Summary.AvgFirstMS != nil {
		t.Fatalf("unexpected empty summary: %+v", page)
	}

	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal empty page: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal empty page: %v", err)
	}
	if items, ok := decoded["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("expected JSON empty array for items, got %#v", decoded["items"])
	}
	if byModel, ok := decoded["by_model"].([]any); !ok || len(byModel) != 0 {
		t.Fatalf("expected JSON empty array for by_model, got %#v", decoded["by_model"])
	}
	summaryMap, ok := decoded["summary"].(map[string]any)
	if !ok {
		t.Fatalf("expected summary object, got %#v", decoded["summary"])
	}
	for _, key := range []string{"avg_first_ms", "first_p50_ms", "first_p95_ms", "cache_hit_ratio", "output_tps"} {
		if v, exists := summaryMap[key]; !exists || v != nil {
			t.Fatalf("expected %s=null, got exists=%v val=%#v", key, exists, v)
		}
	}
	if summaryMap["cache_samples"] != float64(0) || summaryMap["tps_samples"] != float64(0) {
		t.Fatal("empty summary should report zero cache and TPS samples")
	}
}

func TestHistoryWrapAndOrder(t *testing.T) {
	t.Run("capacity one", func(t *testing.T) {
		h := NewHistory(1)
		h.Add(Record{ID: "r1", Model: "m1"})
		h.Add(Record{ID: "r2", Model: "m2"})

		p := h.Query(Filter{})
		if p.Total != 1 || len(p.Items) != 1 || p.Items[0].ID != "r2" {
			t.Fatalf("got %+v, want single item r2", p)
		}
	})

	t.Run("multiple wraps preserve newest inserted first", func(t *testing.T) {
		h := NewHistory(4)
		base := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

		// Deliberately give newer insertions earlier StartedAt to verify insertion order.
		for i := 1; i <= 10; i++ {
			h.Add(Record{
				ID:        fmt.Sprintf("req-%d", i),
				StartedAt: base.Add(-time.Duration(i) * time.Second),
				Model:     "m",
				Outcome:   Completed,
			})
			p := h.Query(Filter{Limit: 10})
			wantLen := min(i, 4)
			if p.Total != wantLen || len(p.Items) != wantLen {
				t.Fatalf("step %d: total=%d len=%d, want %d", i, p.Total, len(p.Items), wantLen)
			}
			for j := 0; j < wantLen; j++ {
				wantID := fmt.Sprintf("req-%d", i-j)
				if p.Items[j].ID != wantID {
					t.Fatalf("step %d item[%d] = %s, want %s", i, j, p.Items[j].ID, wantID)
				}
			}
		}
	})
}

func TestHistoryFiltersAndTimeWindows(t *testing.T) {
	h := NewHistory(16)
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cst := time.FixedZone("CST", 8*3600)

	records := []Record{
		{
			ID: "r1", StartedAt: t0,
			Seat: "seat-a", KeyID: "key-1", Model: "gpt-5",
			Protocol: "responses", Backend: "api-1", Outcome: Completed,
		},
		{
			ID: "r2", StartedAt: t0.Add(10 * time.Second),
			Seat: "seat-a", KeyID: "key-2", Model: "claude-4",
			Protocol: "anthropic", Backend: "api-2", Outcome: Failed,
		},
		{
			ID: "r3", StartedAt: t0.Add(20 * time.Second).In(cst),
			Seat: "seat-b", KeyID: "key-1", Model: "gpt-5",
			Protocol: "chat", Backend: "cli-1", Outcome: Incomplete,
		},
		{
			ID: "r4", StartedAt: t0.Add(30 * time.Second),
			Seat: "seat-b", KeyID: "key-3", Model: "gemini-3",
			Protocol: "gemini", Backend: "api-1", Outcome: Cancelled,
		},
	}
	for _, r := range records {
		h.Add(r)
	}

	cases := []struct {
		name    string
		filter  Filter
		wantIDs []string
	}{
		{"seat exact", Filter{Seat: "seat-a"}, []string{"r2", "r1"}},
		{"seat case sensitive", Filter{Seat: "Seat-A"}, nil},
		{"model exact", Filter{Model: "gpt-5"}, []string{"r3", "r1"}},
		{"model no partial", Filter{Model: "gpt"}, nil},
		{"backend exact", Filter{Backend: "api-1"}, []string{"r4", "r1"}},
		{"protocol exact", Filter{Protocol: "anthropic"}, []string{"r2"}},
		{"outcome exact", Filter{Outcome: Incomplete}, []string{"r3"}},
		{"request id exact", Filter{RequestID: "r4"}, []string{"r4"}},
		{"key id exact", Filter{KeyID: "key-1"}, []string{"r3", "r1"}},
		{"combined filters", Filter{Seat: "seat-a", Model: "gpt-5", KeyID: "key-1"}, []string{"r1"}},
		{"since inclusive", Filter{Since: t0.Add(10 * time.Second)}, []string{"r4", "r3", "r2"}},
		{"until exclusive", Filter{Until: t0.Add(20 * time.Second)}, []string{"r2", "r1"}},
		{
			"since inclusive until exclusive across timezones",
			Filter{Since: t0.Add(10 * time.Second).In(cst), Until: t0.Add(30 * time.Second).In(cst)},
			[]string{"r3", "r2"},
		},
		{"exact instant window empty", Filter{Since: t0, Until: t0}, nil},
		{"inverted window empty", Filter{Since: t0.Add(20 * time.Second), Until: t0.Add(10 * time.Second)}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := h.Query(tc.filter)
			if p.Items == nil || p.ByModel == nil {
				t.Fatalf("nil slices in page: %+v", p)
			}
			if p.Total != len(tc.wantIDs) || len(p.Items) != len(tc.wantIDs) {
				t.Fatalf("got total=%d len=%d, want %d", p.Total, len(p.Items), len(tc.wantIDs))
			}
			for i, wantID := range tc.wantIDs {
				if p.Items[i].ID != wantID {
					t.Fatalf("item[%d] = %s, want %s", i, p.Items[i].ID, wantID)
				}
			}
		})
	}
}

func TestHistoryPaginationAndIndependentSummary(t *testing.T) {
	h := NewHistory(200)
	for i := 1; i <= 150; i++ {
		model := "alpha"
		outcome := Completed
		if i%3 == 0 {
			model = "beta"
			outcome = Failed
		}
		h.Add(Record{
			ID:         fmt.Sprintf("r-%03d", i),
			Model:      model,
			Outcome:    outcome,
			DurationMS: 100,
			FirstMS:    i64(20),
			Usage: Usage{
				Input:  i64(10),
				Output: i64(5),
				Total:  i64(15),
			},
		})
	}

	// Default limit = 25 (for 0 and negative).
	for _, lim := range []int{0, -5} {
		p := h.Query(Filter{Limit: lim})
		if len(p.Items) != 25 || p.Total != 150 {
			t.Fatalf("limit=%d: len=%d total=%d, want 25/150", lim, len(p.Items), p.Total)
		}
		if p.Items[0].ID != "r-150" || p.Items[24].ID != "r-126" {
			t.Fatalf("limit=%d: first=%s last=%s", lim, p.Items[0].ID, p.Items[24].ID)
		}
	}

	// Clamped max limit = 100.
	pMax := h.Query(Filter{Limit: 500})
	if len(pMax.Items) != 100 || pMax.Total != 150 {
		t.Fatalf("limit=500: len=%d total=%d, want 100/150", len(pMax.Items), pMax.Total)
	}

	// Offset window + summary independence.
	pOff := h.Query(Filter{Limit: 10, Offset: 145})
	if len(pOff.Items) != 5 || pOff.Total != 150 {
		t.Fatalf("offset=145: len=%d total=%d, want 5/150", len(pOff.Items), pOff.Total)
	}
	if pOff.Items[0].ID != "r-005" || pOff.Items[4].ID != "r-001" {
		t.Fatalf("offset=145: first=%s last=%s", pOff.Items[0].ID, pOff.Items[4].ID)
	}
	if pOff.Summary.Requests != 150 || pOff.Summary.Completed != 100 || pOff.Summary.Failed != 50 {
		t.Fatalf("summary not independent of pagination: %+v", pOff.Summary)
	}
	if pOff.Summary.TotalTokens != 150*15 || pOff.Summary.KnownUsage != 150 {
		t.Fatalf("unexpected token summary: %+v", pOff.Summary)
	}
	if len(pOff.ByModel) != 2 || pOff.ByModel[0].Model != "alpha" || pOff.ByModel[0].Requests != 100 || pOff.ByModel[1].Model != "beta" || pOff.ByModel[1].Requests != 50 {
		t.Fatalf("unexpected by_model: %+v", pOff.ByModel)
	}

	// Offset past end & math.MaxInt must keep non-nil empty Items and full Summary.
	for _, off := range []int{150, 999, math.MaxInt} {
		pPast := h.Query(Filter{Limit: 25, Offset: off})
		if pPast.Items == nil || len(pPast.Items) != 0 {
			t.Fatalf("offset=%d: expected non-nil empty items, got %#v", off, pPast.Items)
		}
		if pPast.Total != 150 || pPast.Summary.Requests != 150 || len(pPast.ByModel) != 2 {
			t.Fatalf("offset=%d: summary/by_model missing: %+v", off, pPast)
		}
	}

	// Negative offset behaves like 0.
	pNegOff := h.Query(Filter{Limit: 2, Offset: -10})
	if len(pNegOff.Items) != 2 || pNegOff.Items[0].ID != "r-150" || pNegOff.Items[1].ID != "r-149" {
		t.Fatalf("negative offset: got %+v", pNegOff.Items)
	}
}

func TestHistoryUsageOutcomesAveragesAndModelSummaryJSON(t *testing.T) {
	h := NewHistory(16)

	// 1. Completed with full pre-computed usage & FirstMS = 0 (known zero != nil).
	h.Add(Record{
		ID: "1", Model: "model-b", Outcome: Completed,
		DurationMS: 100, FirstMS: i64(0),
		Usage: Usage{Input: i64(100), Output: i64(50), Cached: i64(20), Total: i64(150)},
	})
	// 2. Failed with partial reported tokens (Total nil -> should NOT count in KnownUsage, still aggregate Input/Cached).
	h.Add(Record{
		ID: "2", Model: "model-b", Outcome: Failed,
		DurationMS: 200, FirstMS: nil,
		Usage: Usage{Input: i64(40), Cached: i64(10)},
	})
	// 3. Incomplete with Total=0 (zero is known -> increments KnownUsage) and known FirstMS.
	h.Add(Record{
		ID: "3", Model: "model-a", Outcome: Incomplete,
		DurationMS: 300, FirstMS: i64(60),
		Usage: Usage{Output: i64(12), Total: i64(0)},
	})
	// 4. Cancelled with missing usage & FirstMS=nil.
	h.Add(Record{
		ID: "4", Model: "model-a", Outcome: Cancelled,
		DurationMS: 400, FirstMS: nil,
	})
	// 5. Rejected with missing usage & FirstMS=nil.
	h.Add(Record{
		ID: "5", Model: "model-c", Outcome: Rejected,
		DurationMS: 500, FirstMS: nil,
	})
	// 6. Unknown outcome still counted in Requests/Total and duration average.
	h.Add(Record{
		ID: "6", Model: "model-d", Outcome: "custom",
		DurationMS: 600, FirstMS: i64(90),
		Usage: Usage{Total: i64(30)},
	})

	p := h.Query(Filter{})
	s := p.Summary
	if p.Total != 6 || s.Requests != 6 {
		t.Fatalf("requests = %d/%d, want 6", p.Total, s.Requests)
	}
	if s.Completed != 1 || s.Failed != 1 || s.Incomplete != 1 || s.Cancelled != 1 || s.Rejected != 1 {
		t.Fatalf("unexpected outcome counts: %+v", s)
	}
	if s.KnownInput != 2 || s.KnownOutput != 2 || s.KnownCached != 2 {
		t.Fatalf("partial usage coverage: %+v", s)
	}
	if s.KnownUsage != 3 {
		t.Fatalf("known_usage = %d, want 3", s.KnownUsage)
	}
	if s.InputTokens != 140 || s.OutputTokens != 62 || s.CachedTokens != 30 || s.TotalTokens != 180 {
		t.Fatalf("unexpected token sums: %+v", s)
	}
	// Duration mean: (100+200+300+400+500+600)/6 = 350.
	if s.AvgDurationMS != 350 {
		t.Fatalf("avg_duration_ms = %d, want 350", s.AvgDurationMS)
	}
	// FirstMS known values: 0, 60, 90 -> mean = 50.
	if s.AvgFirstMS == nil || *s.AvgFirstMS != 50 {
		t.Fatalf("avg_first_ms = %v, want 50", s.AvgFirstMS)
	}

	// ByModel order: requests desc, then model asc.
	// model-a (2), model-b (2), model-c (1), model-d (1).
	wantOrder := []struct {
		model    string
		requests int
		firstNil bool
		firstVal int64
	}{
		{"model-a", 2, false, 60},
		{"model-b", 2, false, 0},
		{"model-c", 1, true, 0},
		{"model-d", 1, false, 90},
	}
	if len(p.ByModel) != len(wantOrder) {
		t.Fatalf("len(by_model) = %d, want %d", len(p.ByModel), len(wantOrder))
	}
	for i, w := range wantOrder {
		got := p.ByModel[i]
		if got.Model != w.model || got.Requests != w.requests {
			t.Fatalf("by_model[%d] = (%s, %d), want (%s, %d)", i, got.Model, got.Requests, w.model, w.requests)
		}
		if w.firstNil {
			if got.AvgFirstMS != nil {
				t.Fatalf("by_model[%d] avg_first_ms = %d, want nil", i, *got.AvgFirstMS)
			}
		} else if got.AvgFirstMS == nil || *got.AvgFirstMS != w.firstVal {
			t.Fatalf("by_model[%d] avg_first_ms = %v, want %d", i, got.AvgFirstMS, w.firstVal)
		}
	}

	// Verify ModelSummary JSON has flattened snake_case Summary fields.
	raw, err := json.Marshal(p.ByModel[0])
	if err != nil {
		t.Fatalf("marshal ModelSummary: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal ModelSummary: %v", err)
	}
	wantKeys := []string{
		"model", "requests", "completed", "failed", "incomplete", "cancelled", "rejected",
		"known_usage", "known_input", "known_output", "known_cached", "input_tokens", "output_tokens", "cached_tokens", "total_tokens",
		"avg_duration_ms", "avg_first_ms", "first_p50_ms", "first_p95_ms", "cache_hit_ratio", "cache_samples", "output_tps", "tps_samples",
	}
	for _, k := range wantKeys {
		if _, ok := m[k]; !ok {
			t.Fatalf("missing flattened JSON key %q in ModelSummary: %s", k, string(raw))
		}
	}
	if len(m) != len(wantKeys) {
		t.Fatalf("unexpected extra keys in ModelSummary JSON: %s", string(raw))
	}
}

func TestHistoryCacheHitRatio(t *testing.T) {
	h := NewHistory(16)
	h.Add(Record{Seat: "other", Model: "a", Usage: Usage{Input: i64(1000), Cached: i64(1000)}})
	h.Add(Record{Seat: "s", Model: "a", Outcome: Failed, Usage: Usage{Input: i64(30), Cached: i64(30)}})
	h.Add(Record{Seat: "s", Model: "b", Usage: Usage{Input: i64(10), Cached: i64(0)}})
	for _, u := range []Usage{
		{Input: i64(100)}, {Cached: i64(5)}, {Input: i64(0), Cached: i64(0)},
		{Input: i64(2), Cached: i64(3)}, {Input: i64(2), Cached: i64(-1)},
	} {
		h.Add(Record{Seat: "s", Model: "c", Usage: u})
	}

	p := h.Query(Filter{Seat: "s", Limit: 1})
	s := p.Summary
	if s.CacheSamples != 2 || s.CacheHitRatio == nil || *s.CacheHitRatio != 0.75 || s.KnownCached != 6 {
		t.Fatalf("wrong paired token ratio across pages: %+v", s)
	}
	if len(p.ByModel) != 3 {
		t.Fatalf("unexpected by_model: %+v", p.ByModel)
	}
	c, a, b := p.ByModel[0], p.ByModel[1], p.ByModel[2]
	if c.CacheSamples != 0 || c.CacheHitRatio != nil ||
		a.CacheSamples != 1 || a.CacheHitRatio == nil || *a.CacheHitRatio != 1 ||
		b.CacheSamples != 1 || b.CacheHitRatio == nil || *b.CacheHitRatio != 0 {
		t.Fatalf("missing, full and zero cache hits should differ: %+v", p.ByModel)
	}
}

func TestHistoryCacheRatioBeyondUint64(t *testing.T) {
	h := NewHistory(4)
	for range 4 {
		h.Add(Record{Usage: Usage{Input: i64(1 << 62), Cached: i64(1 << 60)}})
	}
	s := h.Query(Filter{}).Summary
	if s.CacheSamples != 4 || s.CacheHitRatio == nil || *s.CacheHitRatio != 0.25 {
		t.Fatalf("saturated totals distorted ratio: %+v", s)
	}
}

func TestHistoryPointerImmutability(t *testing.T) {
	h := NewHistory(4)
	first := int64(15)
	dispatch := int64(2)
	path := RunnerPath{FirstMS: 8}
	in, out, cached, total := int64(10), int64(20), int64(5), int64(30)

	h.Add(Record{
		ID:         "r1",
		Model:      "m1",
		Outcome:    Completed,
		FirstMS:    &first,
		DispatchMS: &dispatch,
		RunnerPath: &path,
		Usage:      Usage{Input: &in, Output: &out, Cached: &cached, Total: &total},
	})

	// Mutate caller pointers after Add.
	first, in, out, cached, total = 999, 999, 999, 999, 999
	dispatch, path.FirstMS = 999, 999

	p1 := h.Query(Filter{})
	if *p1.Items[0].FirstMS != 15 || *p1.Items[0].Usage.Total != 30 || p1.Summary.InputTokens != 10 ||
		*p1.Items[0].DispatchMS != 2 || p1.Items[0].RunnerPath.FirstMS != 8 {
		t.Fatalf("caller mutation after Add affected stored record: %+v", p1)
	}

	// Mutate returned pointers after Query.
	*p1.Items[0].FirstMS = 888
	*p1.Items[0].DispatchMS = 888
	p1.Items[0].RunnerPath.FirstMS = 888
	*p1.Items[0].Usage.Input = 888
	*p1.Items[0].Usage.Total = 888

	p2 := h.Query(Filter{})
	if *p2.Items[0].FirstMS != 15 || *p2.Items[0].Usage.Input != 10 || *p2.Items[0].Usage.Total != 30 ||
		*p2.Items[0].DispatchMS != 2 || p2.Items[0].RunnerPath.FirstMS != 8 {
		t.Fatalf("caller mutation after Query affected stored record: %+v", p2)
	}
}

func TestHistoryOverflowSafety(t *testing.T) {
	h := NewHistory(8)
	for i := 0; i < 3; i++ {
		h.Add(Record{
			ID:         fmt.Sprintf("big-%d", i),
			Model:      "m",
			Outcome:    Completed,
			DurationMS: math.MaxInt64,
			FirstMS:    i64(math.MaxInt64),
			Usage: Usage{
				Input:  i64(math.MaxInt64 - 5),
				Output: i64(math.MaxInt64),
				Cached: i64(math.MaxInt64),
				Total:  i64(math.MaxInt64),
			},
		})
	}

	p := h.Query(Filter{})
	s := p.Summary
	if s.InputTokens != math.MaxInt64 || s.OutputTokens != math.MaxInt64 || s.CachedTokens != math.MaxInt64 || s.TotalTokens != math.MaxInt64 {
		t.Fatalf("expected saturated int64 token sums, got %+v", s)
	}
	if s.AvgDurationMS != math.MaxInt64 {
		t.Fatalf("avg_duration_ms = %d, want MaxInt64", s.AvgDurationMS)
	}
	if s.AvgFirstMS == nil || *s.AvgFirstMS != math.MaxInt64 {
		t.Fatalf("avg_first_ms = %v, want MaxInt64", s.AvgFirstMS)
	}

	// Exact average across MaxInt64 + 1 = 2^63 -> mean = 2^62.
	h2 := NewHistory(4)
	h2.Add(Record{ID: "a", DurationMS: math.MaxInt64, FirstMS: i64(math.MaxInt64)})
	h2.Add(Record{ID: "b", DurationMS: 1, FirstMS: i64(1)})
	p2 := h2.Query(Filter{})
	const wantHalf = int64(1 << 62)
	if p2.Summary.AvgDurationMS != wantHalf || p2.Summary.AvgFirstMS == nil || *p2.Summary.AvgFirstMS != wantHalf {
		t.Fatalf("exact mean overflowed: dur=%d first=%v, want %d", p2.Summary.AvgDurationMS, p2.Summary.AvgFirstMS, wantHalf)
	}
}

func TestHistoryConcurrency(t *testing.T) {
	const capacity = 64
	h := NewHistory(capacity)
	models := []string{"gpt-5", "claude-4", "gemini-3"}
	outcomes := []string{Completed, Failed, Incomplete, Cancelled, Rejected}

	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 400; i++ {
				h.Add(Record{
					ID:         fmt.Sprintf("w%d-%d", worker, i),
					StartedAt:  time.Now(),
					Seat:       fmt.Sprintf("seat-%d", worker%2),
					Model:      models[(worker+i)%len(models)],
					Outcome:    outcomes[i%len(outcomes)],
					DurationMS: int64(i + 1),
					FirstMS:    i64(int64(i%50 + 1)),
					Usage: Usage{
						Input:  i64(10),
						Output: i64(5),
						Total:  i64(15),
					},
				})
			}
		}(w)
	}

	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func(reader int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				var f Filter
				if reader%2 == 0 {
					f.Model = models[i%len(models)]
				}
				f.Limit = (i % 40) + 1
				f.Offset = i % 10
				p := h.Query(f)
				if p.Items == nil || p.ByModel == nil {
					t.Errorf("nil slice returned during concurrent query")
					return
				}
				if p.Total > capacity || len(p.Items) > capacity {
					t.Errorf("exceeded capacity: total=%d len=%d", p.Total, len(p.Items))
					return
				}
				if p.Total != p.Summary.Requests {
					t.Errorf("total=%d != summary.requests=%d", p.Total, p.Summary.Requests)
					return
				}
				sumByModel := 0
				for _, m := range p.ByModel {
					sumByModel += m.Requests
				}
				if sumByModel != p.Total {
					t.Errorf("sum(by_model.requests)=%d != total=%d", sumByModel, p.Total)
					return
				}
			}
		}(r)
	}

	wg.Wait()

	final := h.Query(Filter{Limit: 100})
	if final.Total != capacity || len(final.Items) != capacity {
		t.Fatalf("final total=%d len=%d, want %d", final.Total, len(final.Items), capacity)
	}
}
