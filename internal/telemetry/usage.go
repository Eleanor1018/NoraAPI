package telemetry

import "math"

// Empty reports whether all token counts are absent.
func (u Usage) Empty() bool {
	return u.Input == nil && u.Output == nil && u.Total == nil && u.Cached == nil
}

// Normalized returns a copy of u with negative counts dropped. When
// deriveTotal is true and Total is absent, it derives Total from Input+Output
// if both are present and do not overflow int64.
func (u Usage) Normalized(deriveTotal bool) Usage {
	out := Usage{
		Input:  nonNegInt64(u.Input),
		Output: nonNegInt64(u.Output),
		Total:  nonNegInt64(u.Total),
		Cached: nonNegInt64(u.Cached),
	}
	if deriveTotal && out.Total == nil && out.Input != nil && out.Output != nil && *out.Input <= math.MaxInt64-*out.Output {
		total := *out.Input + *out.Output
		out.Total = &total
	}
	return out
}

// NormalizeUsage normalizes u and returns nil if u is nil or empty.
func NormalizeUsage(u *Usage, deriveTotal bool) *Usage {
	if u == nil {
		return nil
	}
	n := u.Normalized(deriveTotal)
	if n.Empty() {
		return nil
	}
	return &n
}

func nonNegInt64(v *int64) *int64 {
	if v == nil || *v < 0 {
		return nil
	}
	n := *v
	return &n
}
