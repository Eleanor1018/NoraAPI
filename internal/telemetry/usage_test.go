package telemetry

import (
	"math"
	"testing"
)

func i64(v int64) *int64 { return &v }

func sameInt64(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameUsage(a, b Usage) bool {
	return sameInt64(a.Input, b.Input) && sameInt64(a.Output, b.Output) &&
		sameInt64(a.Total, b.Total) && sameInt64(a.Cached, b.Cached)
}

func TestUsageNormalized(t *testing.T) {
	for _, tc := range []struct {
		name        string
		in          Usage
		deriveTotal bool
		want        Usage
		empty       bool
	}{
		{
			name:        "empty",
			deriveTotal: true,
			empty:       true,
		},
		{
			name:        "preserve_vendor_total_and_zero_cached",
			in:          Usage{Input: i64(100), Output: i64(50), Total: i64(210), Cached: i64(0)},
			deriveTotal: true,
			want:        Usage{Input: i64(100), Output: i64(50), Total: i64(210), Cached: i64(0)},
		},
		{
			name:        "derive_total_including_zero",
			in:          Usage{Input: i64(0), Output: i64(0), Cached: i64(0)},
			deriveTotal: true,
			want:        Usage{Input: i64(0), Output: i64(0), Total: i64(0), Cached: i64(0)},
		},
		{
			name:        "derive_total_at_max_int64",
			in:          Usage{Input: i64(math.MaxInt64 - 1), Output: i64(1)},
			deriveTotal: true,
			want:        Usage{Input: i64(math.MaxInt64 - 1), Output: i64(1), Total: i64(math.MaxInt64)},
		},
		{
			name:        "do_not_derive_total_when_disabled",
			in:          Usage{Input: i64(100), Output: i64(50)},
			deriveTotal: false,
			want:        Usage{Input: i64(100), Output: i64(50)},
		},
		{
			name:        "drop_negative_fields_without_deriving",
			in:          Usage{Input: i64(10), Output: i64(-1), Total: i64(math.MinInt64), Cached: i64(-5)},
			deriveTotal: true,
			want:        Usage{Input: i64(10)},
		},
		{
			name:        "drop_negative_total_and_derive",
			in:          Usage{Input: i64(10), Output: i64(5), Total: i64(-1)},
			deriveTotal: true,
			want:        Usage{Input: i64(10), Output: i64(5), Total: i64(15)},
		},
		{
			name:        "all_negative_becomes_empty",
			in:          Usage{Input: i64(-1), Output: i64(-2), Total: i64(-3), Cached: i64(math.MinInt64)},
			deriveTotal: true,
			empty:       true,
		},
		{
			name:        "overflow_skips_derived_total",
			in:          Usage{Input: i64(math.MaxInt64), Output: i64(1)},
			deriveTotal: true,
			want:        Usage{Input: i64(math.MaxInt64), Output: i64(1)},
		},
		{
			name:        "max_plus_max_overflow_skips_derived_total",
			in:          Usage{Input: i64(math.MaxInt64), Output: i64(math.MaxInt64)},
			deriveTotal: true,
			want:        Usage{Input: i64(math.MaxInt64), Output: i64(math.MaxInt64)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.Normalized(tc.deriveTotal)
			if !sameUsage(got, tc.want) || got.Empty() != tc.empty {
				t.Fatalf("Normalized(%v) = %+v (empty=%v), want %+v (empty=%v)",
					tc.deriveTotal, got, got.Empty(), tc.want, tc.empty)
			}
			ptr := NormalizeUsage(&tc.in, tc.deriveTotal)
			if tc.empty {
				if ptr != nil {
					t.Fatalf("NormalizeUsage = %+v, want nil", ptr)
				}
			} else if ptr == nil || !sameUsage(*ptr, tc.want) {
				t.Fatalf("NormalizeUsage = %+v, want %+v", ptr, tc.want)
			}
		})
	}

	if NormalizeUsage(nil, true) != nil {
		t.Fatal("NormalizeUsage(nil) != nil")
	}

	in, out, tot, cached := int64(10), int64(5), int64(15), int64(2)
	got := (Usage{Input: &in, Output: &out, Total: &tot, Cached: &cached}).Normalized(true)
	in, out, tot, cached = 99, 99, 99, 99
	if !sameUsage(got, Usage{Input: i64(10), Output: i64(5), Total: i64(15), Cached: i64(2)}) {
		t.Fatalf("normalized usage aliased caller pointers: %+v", got)
	}
}
