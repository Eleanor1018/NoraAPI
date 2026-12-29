package telemetry

import (
	"bytes"
	"encoding/json"
	"time"
)

// Valid restricts both ends of the internal stream to known Codex decisions.
// Each runner stage is a disjoint part of its own first-content time.
func (p RunnerPath) Valid() bool {
	switch p.Mode {
	case "new":
	case "continue", "tool":
		if !p.ProcessReused || p.Fallback != "" {
			return false
		}
	default:
		return false
	}
	switch p.Fallback {
	case "", "no_scope", "no_checkpoint", "history", "tool_mismatch", "disabled":
	default:
		return false
	}
	switch p.Decision {
	case "", "text", "tool_wait", "reasoning", "compaction", "intermediate", "unknown",
		"tool_kind", "tool_missing", "tool_identity", "tool_id", "tool_args",
		"multiple", "incomplete", "tool_rejected", "process_limit", "untracked":
	default:
		return false
	}
	if p.FirstMS < 0 || p.FirstMS > (10*time.Minute).Milliseconds() {
		return false
	}
	left := p.FirstMS
	for _, ms := range [...]int64{p.StartupMS, p.VerifyMS, p.PrepareMS, p.WaitMS} {
		if ms < 0 || ms > left {
			return false
		}
		left -= ms
	}
	switch p.FirstEvent {
	case "":
		if p.FirstEventUS != 0 {
			return false
		}
	case "reasoning", "message", "tool":
		if p.FirstEventUS <= 0 || p.FirstEventUS < p.StartAckUS || p.FirstEventUS/1000 > p.WaitMS {
			return false
		}
	default:
		return false
	}
	return p.StartAckUS >= 0 && p.StartAckUS/1000 <= p.WaitMS && (p.Mode != "tool" || p.StartAckUS == 0)
}

// DecodeRunnerPath drops an entire optional diagnostic on a schema mismatch.
// In particular a missing duration must not turn into a measured zero.
func DecodeRunnerPath(raw []byte) *RunnerPath {
	if len(raw) == 0 || len(raw) > 1024 {
		return nil
	}
	var p RunnerPath
	fields := map[string]any{
		"first_event": &p.FirstEvent, "first_event_us": &p.FirstEventUS, "final_only": &p.FinalOnly,
		"start_ack_us": &p.StartAckUS, "paired_reasoning": &p.PairedReasoning,
		"process_reused": &p.ProcessReused, "mode": &p.Mode, "fallback": &p.Fallback,
		"decision": &p.Decision, "startup_ms": &p.StartupMS, "verify_ms": &p.VerifyMS,
		"prepare_ms": &p.PrepareMS, "wait_ms": &p.WaitMS, "first_ms": &p.FirstMS,
	}
	raw = bytes.TrimSpace(raw)
	dec := json.NewDecoder(bytes.NewReader(raw))
	if start, _ := dec.Token(); start != json.Delim('{') {
		return nil
	}
	for dec.More() {
		name, _ := dec.Token()
		key, _ := name.(string)
		dst, known := fields[key]
		// Decode into the typed pointer, detecting an explicit null.
		if !known || dec.Decode(&dst) != nil || dst == nil {
			return nil
		}
		delete(fields, key)
	}
	_, missingKind := fields["first_event"]
	_, missingOffset := fields["first_event_us"]
	if missingKind != missingOffset || (!missingKind && p.FirstEvent == "") {
		return nil
	}
	delete(fields, "first_event")
	delete(fields, "first_event_us")
	delete(fields, "final_only")
	delete(fields, "start_ack_us")
	delete(fields, "paired_reasoning")
	delete(fields, "fallback")
	delete(fields, "decision")
	if end, _ := dec.Token(); end != json.Delim('}') || dec.InputOffset() != int64(len(raw)) || len(fields) != 0 || !p.Valid() {
		return nil
	}
	return &p
}
