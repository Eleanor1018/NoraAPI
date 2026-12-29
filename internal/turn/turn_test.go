package turn

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func i64(v int64) *int64 { return &v }

func TestPathIsPerTurn(t *testing.T) {
	parent := t.Context()
	var a, b telemetry.RunnerPath
	first, second := WithPath(parent, &a), WithPath(parent, &b)
	Path(first).Mode = "new"
	if Path(parent) != nil || a.Mode != "new" || Path(second) != &b || b.Mode != "" {
		t.Fatal("turn diagnostics were shared or lost")
	}
}

func TestEventUsageJSON(t *testing.T) {
	raw, err := json.Marshal(Event{Delta: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"usage"`) {
		t.Fatalf("unexpected usage field: %s", raw)
	}
	var plain Event
	if err := json.Unmarshal(raw, &plain); err != nil || plain.Delta != "hi" || plain.Usage != nil {
		t.Fatalf("plain round-trip failed: %+v %v", plain, err)
	}

	raw, err = json.Marshal(Event{Usage: &telemetry.Usage{
		Input:  i64(120),
		Output: i64(45),
		Total:  i64(165),
		Cached: i64(0),
	}})
	if err != nil {
		t.Fatal(err)
	}
	var got Event
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.KeepAlive || got.Delta != "" || got.Call != nil || got.Usage == nil {
		t.Fatalf("expected usage-only event, got %+v", got)
	}
	if got.Usage.Input == nil || *got.Usage.Input != 120 ||
		got.Usage.Output == nil || *got.Usage.Output != 45 ||
		got.Usage.Total == nil || *got.Usage.Total != 165 ||
		got.Usage.Cached == nil || *got.Usage.Cached != 0 {
		t.Fatalf("unexpected usage values: %+v", got.Usage)
	}

	raw, err = json.Marshal(Event{Usage: &telemetry.Usage{Input: i64(10)}})
	if err != nil {
		t.Fatal(err)
	}
	var partial Event
	if err := json.Unmarshal(raw, &partial); err != nil || partial.Usage == nil {
		t.Fatalf("partial round-trip failed: %+v %v", partial, err)
	}
	if partial.Usage.Input == nil || *partial.Usage.Input != 10 ||
		partial.Usage.Output != nil || partial.Usage.Total != nil || partial.Usage.Cached != nil {
		t.Fatalf("nil fields were not preserved: %+v", partial.Usage)
	}
}
