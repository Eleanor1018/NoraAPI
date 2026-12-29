package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRunnerPathValidation(t *testing.T) {
	for _, p := range []RunnerPath{
		{Mode: "new"},
		{Mode: "new", StartAckUS: 124, FirstEvent: "reasoning", FirstEventUS: 1999, FirstMS: 1, WaitMS: 1, FinalOnly: true},
		{Mode: "tool", ProcessReused: true, FirstEvent: "tool", FirstEventUS: 750},
		{Mode: "new", Fallback: "tool_mismatch", Decision: "tool_wait", StartupMS: 50, VerifyMS: 10, PrepareMS: 5, WaitMS: 27, FirstMS: 92, StartAckUS: 1317},
		{Mode: "continue", ProcessReused: true, Decision: "text", PairedReasoning: true},
		{Mode: "tool", ProcessReused: true, Decision: "untracked"},
	} {
		raw, err := json.Marshal(p)
		if got := DecodeRunnerPath(raw); err != nil || got == nil || *got != p {
			t.Fatalf("round-trip %s: got %+v, err %v", raw, got, err)
		}
	}

	const good = `{"process_reused":false,"mode":"new","startup_ms":1,"verify_ms":2,"prepare_ms":3,"wait_ms":4,"first_ms":10}`
	for _, bad := range []string{
		"", "null", "{}", good + "{}", strings.Repeat(" ", 1024) + good,
		strings.Replace(good, `"process_reused":false,`, "", 1),
		strings.Replace(good, `"verify_ms":2,`, "", 1),
		strings.Replace(good, `"verify_ms":2`, `"verify_ms":null`, 1),
		strings.Replace(good, "false", "null", 1),
		strings.Replace(good, "false", "1", 1),
		strings.Replace(good, "new", "private", 1),
		strings.Replace(good, "new", "continue", 1),
		strings.Replace(good, "10", "9", 1),
		strings.Replace(good, "10", "600001", 1),
		strings.Replace(good, ":4", ":-1", 1),
		strings.Replace(good, ":4", ":9223372036854775807", 1),
		strings.Replace(good, "{", `{"decision":"private",`, 1),
		strings.Replace(good, "{", `{"fallback":"private",`, 1),
		strings.Replace(good, "{", `{"mode":"private",`, 1),
		strings.Replace(good, "{", `{"start_ack_us":-1,`, 1),
		strings.Replace(good, "{", `{"start_ack_us":5000,`, 1),
		strings.Replace(good, "{", `{"thread_id":"private",`, 1),
		strings.Replace(good, "{", `{"first_event":"unknown","first_event_us":23,`, 1),
		strings.Replace(good, "{", `{"first_event":"message",`, 1),
		strings.Replace(good, "{", `{"first_event_us":0,`, 1),
		strings.Replace(good, "{", `{"first_event":"tool","first_event_us":5000,`, 1),
		strings.Replace(good, "{", `{"first_event":"message","first_event_us":10,"start_ack_us":11,`, 1),
		strings.Replace(good, "{", `{"final_only":null,`, 1),
	} {
		if p := DecodeRunnerPath([]byte(bad)); p != nil {
			t.Errorf("accepted invalid path %s: %+v", bad, p)
		}
	}
}
