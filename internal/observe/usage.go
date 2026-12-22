package observe

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

type countState uint8

const (
	countAbsent countState = iota
	countValid
	countInvalid
)

type tokenCount struct {
	state countState
	val   int64
}

func (c *tokenCount) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*c = tokenCount{state: countAbsent}
		return nil
	}
	if b[0] == '-' {
		*c = tokenCount{state: countInvalid}
		return nil
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || n < 0 {
		*c = tokenCount{state: countInvalid}
		return nil
	}
	*c = tokenCount{state: countValid, val: n}
	return nil
}

func safeAdd(a, b int64) (int64, bool) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}

type usageSnapshot struct {
	input  tokenCount
	output tokenCount
	total  tokenCount
	cached tokenCount
}

func (u *usageSnapshot) replace(input, output, total, cached tokenCount) {
	if input.state == countValid {
		u.input = input
	}
	if output.state == countValid {
		u.output = output
	}
	if total.state == countValid {
		u.total = total
	}
	if cached.state == countValid {
		u.cached = cached
	}
}

func (u usageSnapshot) toTelemetry() telemetry.Usage {
	return telemetry.Usage{
		Input:  int64Ptr(u.input),
		Output: int64Ptr(u.output),
		Total:  int64Ptr(u.total),
		Cached: int64Ptr(u.cached),
	}
}

func int64Ptr(c tokenCount) *int64 {
	if c.state != countValid {
		return nil
	}
	v := c.val
	return &v
}

type anthropicUsageState struct {
	input       tokenCount
	cacheCreate tokenCount
	cacheRead   tokenCount
}

func (a *anthropicUsageState) apply(dst *usageSnapshot, input, cacheCreate, cacheRead, output, total tokenCount) {
	if input.state != countAbsent {
		a.input = input
	}
	if cacheCreate.state != countAbsent {
		a.cacheCreate = cacheCreate
	}
	if cacheRead.state != countAbsent {
		a.cacheRead = cacheRead
	}

	if a.input.state == countInvalid || a.cacheCreate.state == countInvalid || a.cacheRead.state == countInvalid {
		dst.input = tokenCount{state: countInvalid}
	} else {
		var sum int64
		var any bool
		ok := true
		for _, part := range [3]tokenCount{a.input, a.cacheCreate, a.cacheRead} {
			if part.state != countValid {
				continue
			}
			any = true
			sum, ok = safeAdd(sum, part.val)
			if !ok {
				break
			}
		}
		if any {
			if ok {
				dst.input = tokenCount{state: countValid, val: sum}
			} else {
				dst.input = tokenCount{state: countInvalid}
			}
		}
	}

	if a.cacheRead.state == countValid {
		dst.cached = a.cacheRead
	} else if a.cacheRead.state == countInvalid {
		dst.cached = tokenCount{state: countInvalid}
	}
	if output.state == countValid {
		dst.output = output
	}
	if total.state == countValid {
		dst.total = total
	}
}

func hasJSONValue(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && !bytes.Equal(b, []byte("null"))
}

func hasErrorValue(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) || bytes.Equal(b, []byte(`""`)) {
		return false
	}
	return true
}
