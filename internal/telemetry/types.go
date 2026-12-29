// Package telemetry defines the sanitized record shared by protocol observers,
// the scheduler and the operator console. It must never carry request bodies.
package telemetry

import "time"

const (
	Completed  = "completed"
	Failed     = "failed"
	Incomplete = "incomplete"
	Cancelled  = "cancelled"
	Rejected   = "rejected"
)

// Usage fields are snapshots. Nil means the vendor did not report a count.
type Usage struct {
	Input  *int64 `json:"input_tokens"`
	Output *int64 `json:"output_tokens"`
	Total  *int64 `json:"total_tokens"`
	Cached *int64 `json:"cached_tokens"`
}

// RunnerPath contains only bounded Codex decisions and runner-local elapsed
// times. FirstMS runs from dispatch to the local runner after request decoding
// to the first text or tool event.
type RunnerPath struct {
	// Empty completions have no first-content time. Carry the classification
	// separately from the timed path, which is absent in this case.
	EmptyCause      string `json:"-"`
	ProcessReused   bool   `json:"process_reused"`
	PairedReasoning bool   `json:"paired_reasoning,omitempty"`
	Mode            string `json:"mode"`
	Fallback        string `json:"fallback,omitempty"`
	Decision        string `json:"decision,omitempty"`
	StartupMS       int64  `json:"startup_ms"`
	VerifyMS        int64  `json:"verify_ms"`
	PrepareMS       int64  `json:"prepare_ms"`
	WaitMS          int64  `json:"wait_ms"`
	// StartAckUS is nested in WaitMS. Tool replies don't start a new turn.
	StartAckUS int64 `json:"start_ack_us,omitempty"`
	// FirstEventUS is an optional offset inside WaitMS, not a second TTFT.
	FirstEvent   string `json:"first_event,omitempty"`
	FirstEventUS int64  `json:"first_event_us,omitempty"`
	FinalOnly    bool   `json:"final_only,omitempty"`
	FirstMS      int64  `json:"first_ms"`
}

// ValidEmptyCause limits empty completion observations to protocol events.
func ValidEmptyCause(cause string) bool {
	switch cause {
	case "no_message", "empty_message", "final_without_delta", "ambiguous":
		return true
	}
	return false
}

type Record struct {
	ID           string      `json:"id"`
	StartedAt    time.Time   `json:"started_at"`
	Seat         string      `json:"seat"`
	KeyID        string      `json:"key_id"`
	Model        string      `json:"model"`
	Protocol     string      `json:"protocol"`
	Provider     string      `json:"provider"`
	Backend      string      `json:"backend"`
	Kind         string      `json:"kind"`
	Stream       bool        `json:"stream"`
	Status       int         `json:"status"`
	Outcome      string      `json:"outcome"`
	Transport    string      `json:"transport"`
	Reason       string      `json:"reason"`
	EmptyCause   string      `json:"empty_cause,omitempty"`
	QueueMS      int64       `json:"queue_ms"`
	DispatchMS   *int64      `json:"dispatch_ms,omitempty"`
	RunnerPath   *RunnerPath `json:"runner_path,omitempty"`
	FirstMS      *int64      `json:"first_ms"`
	DurationMS   int64       `json:"duration_ms"`
	Candidates   int         `json:"candidates"`
	Selection    string      `json:"selection,omitempty"`
	AffinityMiss string      `json:"affinity_miss,omitempty"`
	Affinity     bool        `json:"affinity"`
	Usage        Usage       `json:"usage"`
}

// MarkContent is called on the first text or tool output, never on heartbeats.
func (r *Record) MarkContent() {
	if r.FirstMS == nil {
		ms := time.Since(r.StartedAt).Milliseconds()
		r.FirstMS = &ms
	}
}
