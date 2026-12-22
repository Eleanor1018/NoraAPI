// Package observe passively detects model outcomes, first content, and normalized
// usage from native HTTP SSE streams and JSON bodies without modifying bytes.
package observe

import (
	"bytes"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

const (
	protocolResponses       = "responses"
	protocolChatCompletions = "chat_completions"
	protocolAnthropic       = "anthropic"
	protocolGemini          = "gemini"
)

const (
	reasonCompleted           = "completed"
	reasonStop                = "stop"
	reasonDone                = "done"
	reasonMessageStop         = "message_stop"
	reasonResponseCancelled   = "response_cancelled"
	reasonResponseFailed      = "response_failed"
	reasonResponseIncomplete  = "response_incomplete"
	reasonStreamError         = "stream_error"
	reasonUpstreamError       = "upstream_error"
	reasonMissingTerminal     = "missing_terminal"
	reasonEventTooLarge       = "event_too_large"
	reasonBodyTooLarge        = "body_too_large"
	reasonEmptyBody           = "empty_body"
	reasonInvalidJSON         = "invalid_json"
	reasonUnsupportedProtocol = "unsupported_protocol"
	reasonUnknownStatus       = "unknown_status"
	reasonUnknownFinishReason = "unknown_finish_reason"
)

// Result holds the sanitized model outcome and normalized usage snapshot.
type Result struct {
	Outcome string
	Reason  string
	Usage   telemetry.Usage
}

// Terminal distinguishes a vendor verdict (including explicit incomplete)
// from a best-effort diagnosis made because the stream ended prematurely.
func (r Result) Terminal() bool {
	switch r.Reason {
	case reasonMissingTerminal, reasonEventTooLarge, reasonBodyTooLarge, reasonEmptyBody, reasonInvalidJSON, reasonUnsupportedProtocol:
		return false
	}
	return r.Outcome != ""
}

// Observer passively inspects raw SSE fragments or complete JSON response bodies.
type Observer struct {
	state observerState
	sse   sseParser
}

// New creates a passive observer for one of "responses", "chat_completions",
// "anthropic", or "gemini".
func New(protocol string) *Observer {
	supported := protocol == protocolResponses ||
		protocol == protocolChatCompletions ||
		protocol == protocolAnthropic ||
		protocol == protocolGemini
	return &Observer{
		state: observerState{
			protocol:  protocol,
			supported: supported,
		},
	}
}

// Feed consumes raw SSE bytes without modifying or retaining chunk.
func (o *Observer) Feed(chunk []byte) {
	if o == nil || !o.state.supported || len(chunk) == 0 {
		return
	}
	o.sse.feed(chunk, o.state.handleEvent, o.state.handleOversized)
}

// JSON inspects a complete JSON response body without modifying or retaining body.
func (o *Observer) JSON(body []byte) {
	if o == nil {
		return
	}
	o.state.jsonMode = true
	if !o.state.supported {
		return
	}
	if len(body) > maxJSONBytes {
		o.state.verdict.raise(telemetry.Incomplete, reasonBodyTooLarge)
		return
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, utf8BOM))
	if len(trimmed) == 0 {
		o.state.verdict.raise(telemetry.Incomplete, reasonEmptyBody)
		return
	}
	if trimmed[0] != '{' {
		o.state.verdict.raise(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	o.state.handleJSON(trimmed)
}

// HasContent reports whether real generated output (text or tool) has been observed.
func (o *Observer) HasContent() bool {
	return o != nil && o.state.hasContent
}

// Result returns the final sanitized outcome and usage at EOF.
// Per the SSE spec, any pending event missing a terminating blank line is discarded.
func (o *Observer) Result() Result {
	if o == nil || !o.state.supported {
		return Result{Outcome: telemetry.Incomplete, Reason: reasonUnsupportedProtocol}
	}
	return o.state.finalize(o.sse.eventTooLarge)
}

type verdict struct {
	kind   string
	reason string
}

func outcomeRank(outcome string) int {
	switch outcome {
	case telemetry.Completed:
		return 1
	case telemetry.Incomplete:
		return 2
	case telemetry.Cancelled:
		return 3
	case telemetry.Failed:
		return 4
	default:
		return 0
	}
}

func (v *verdict) raise(kind, reason string) {
	if outcomeRank(kind) > outcomeRank(v.kind) {
		v.kind = kind
		v.reason = reason
	}
}

type geminiCandidateState struct {
	seen    bool
	verdict verdict
}

type observerState struct {
	protocol   string
	supported  bool
	jsonMode   bool
	hasContent bool
	oversized  bool
	malformed  bool
	sawDone    bool
	verdict    verdict
	pending    verdict
	usage      usageSnapshot

	anthropicUsage  anthropicUsageState
	geminiCands     []geminiCandidateState
	geminiUnbounded bool
}

func (s *observerState) recordPending(v verdict) {
	if v.kind == telemetry.Failed {
		s.verdict.raise(v.kind, v.reason)
		return
	}
	s.pending.raise(v.kind, v.reason)
}

func (s *observerState) handleOversized(event string) {
	s.oversized = true
	if event == "error" {
		s.verdict.raise(telemetry.Failed, reasonStreamError)
		return
	}
	if s.protocol == protocolResponses {
		switch event {
		case "response.failed":
			s.verdict.raise(telemetry.Failed, reasonResponseFailed)
		case "response.cancelled":
			s.verdict.raise(telemetry.Cancelled, reasonResponseCancelled)
		case "response.incomplete":
			s.verdict.raise(telemetry.Incomplete, reasonResponseIncomplete)
		}
	}
}

func (s *observerState) handleEvent(event string, data []byte) {
	switch s.protocol {
	case protocolResponses:
		s.handleResponsesEvent(event, data)
	case protocolChatCompletions:
		s.handleChatEvent(event, data)
	case protocolAnthropic:
		s.handleAnthropicEvent(event, data)
	case protocolGemini:
		s.handleGeminiEvent(event, data)
	}
}

func (s *observerState) handleJSON(body []byte) {
	switch s.protocol {
	case protocolResponses:
		s.handleResponsesJSON(body)
	case protocolChatCompletions:
		s.handleChatJSON(body)
	case protocolAnthropic:
		s.handleAnthropicJSON(body)
	case protocolGemini:
		s.handleGeminiJSON(body)
	}
}

func (s *observerState) result(v verdict) Result {
	return Result{
		Outcome: v.kind,
		Reason:  v.reason,
		Usage:   s.usage.toTelemetry(),
	}
}

func (s *observerState) finalize(sseOversized bool) Result {
	if s.protocol == protocolGemini {
		return s.finalizeGemini(sseOversized)
	}
	if s.jsonMode {
		if s.verdict.kind != "" {
			return s.result(s.verdict)
		}
		return s.result(verdict{telemetry.Incomplete, reasonMissingTerminal})
	}
	switch s.protocol {
	case protocolChatCompletions, protocolAnthropic:
		if s.verdict.kind == telemetry.Failed {
			return s.result(s.verdict)
		}
		if !s.sawDone {
			return s.incompleteEOF(sseOversized)
		}
		if s.pending.kind != "" {
			return s.result(s.pending)
		}
		if s.protocol == protocolChatCompletions {
			return s.result(verdict{telemetry.Completed, reasonDone})
		}
		return s.result(verdict{telemetry.Completed, reasonMessageStop})
	default:
		if s.verdict.kind != "" {
			return s.result(s.verdict)
		}
		return s.incompleteEOF(sseOversized)
	}
}

func (s *observerState) finalizeGemini(sseOversized bool) Result {
	if s.verdict.kind == telemetry.Failed {
		return s.result(s.verdict)
	}

	var (
		seenCount   int
		unfinished  bool
		candVerdict verdict
	)
	for _, c := range s.geminiCands {
		if !c.seen {
			continue
		}
		seenCount++
		if c.verdict.kind == "" {
			unfinished = true
		} else {
			candVerdict.raise(c.verdict.kind, c.verdict.reason)
		}
	}

	combined := s.verdict
	combined.raise(candVerdict.kind, candVerdict.reason)

	if combined.kind == telemetry.Failed || combined.kind == telemetry.Incomplete {
		return s.result(combined)
	}
	if s.geminiUnbounded {
		if s.jsonMode {
			return s.result(verdict{telemetry.Incomplete, reasonMissingTerminal})
		}
		return s.incompleteEOF(sseOversized)
	}
	if unfinished {
		if s.jsonMode && candVerdict.kind == "" && s.hasContent {
			return s.result(verdict{telemetry.Completed, reasonCompleted})
		}
		if s.jsonMode {
			return s.result(verdict{telemetry.Incomplete, reasonMissingTerminal})
		}
		return s.incompleteEOF(sseOversized)
	}
	if seenCount > 0 && combined.kind != "" {
		return s.result(combined)
	}
	if s.jsonMode {
		return s.result(verdict{telemetry.Incomplete, reasonMissingTerminal})
	}
	return s.incompleteEOF(sseOversized)
}

func (s *observerState) incompleteEOF(sseOversized bool) Result {
	reason := reasonMissingTerminal
	switch {
	case s.oversized || sseOversized:
		reason = reasonEventTooLarge
	case s.malformed:
		reason = reasonInvalidJSON
	}
	return s.result(verdict{telemetry.Incomplete, reason})
}
