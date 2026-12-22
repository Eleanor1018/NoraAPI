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
	reasonCompleted             = "completed"
	reasonStop                  = "stop"
	reasonToolCalls             = "tool_calls"
	reasonFunctionCall          = "function_call"
	reasonDone                  = "done"
	reasonEndTurn               = "end_turn"
	reasonToolUse               = "tool_use"
	reasonStopSequence          = "stop_sequence"
	reasonMessageStop           = "message_stop"
	reasonResponseCancelled     = "response_cancelled"
	reasonResponseFailed        = "response_failed"
	reasonResponseIncomplete    = "response_incomplete"
	reasonStreamError           = "stream_error"
	reasonUpstreamError         = "upstream_error"
	reasonFinishError           = "finish_error"
	reasonMalformedFunctionCall = "malformed_function_call"
	reasonUnexpectedToolCall    = "unexpected_tool_call"
	reasonTooManyToolCalls      = "too_many_tool_calls"
	reasonMissingTerminal       = "missing_terminal"
	reasonEventTooLarge         = "event_too_large"
	reasonBodyTooLarge          = "body_too_large"
	reasonEmptyBody             = "empty_body"
	reasonInvalidJSON           = "invalid_json"
	reasonUnsupportedProtocol   = "unsupported_protocol"
	reasonMaxOutputTokens       = "max_output_tokens"
	reasonMaxTokens             = "max_tokens"
	reasonLength                = "length"
	reasonContentFilter         = "content_filter"
	reasonRefusal               = "refusal"
	reasonPauseTurn             = "pause_turn"
	reasonPromptBlocked         = "prompt_blocked"
	reasonSafety                = "safety"
	reasonRecitation            = "recitation"
	reasonProhibitedContent     = "prohibited_content"
	reasonBlocklist             = "blocklist"
	reasonSPII                  = "spii"
	reasonImageSafety           = "image_safety"
	reasonLanguage              = "language"
	reasonNoImage               = "no_image"
	reasonOther                 = "other"
	reasonUnknownStatus         = "unknown_status"
	reasonUnknownFinishReason   = "unknown_finish_reason"
)

// Result holds the sanitized model outcome and normalized usage snapshot.
type Result struct {
	Outcome string
	Reason  string
	Usage   telemetry.Usage
}

// Observer passively inspects raw SSE fragments or complete JSON response bodies.
type Observer struct {
	state observerState
	sse   sseParser
}

// New creates a passive observer for one of "responses", "chat_completions",
// "anthropic", or "gemini".
func New(protocol string) *Observer {
	supported := false
	switch protocol {
	case protocolResponses, protocolChatCompletions, protocolAnthropic, protocolGemini:
		supported = true
	}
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
	o.sse.feed(chunk, o.state.handleEvent, func() {
		o.state.oversized = true
	})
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
		o.state.setOutcome(telemetry.Incomplete, reasonBodyTooLarge)
		return
	}
	trimmed := bytes.TrimPrefix(body, utf8BOM)
	trimmed = bytes.TrimSpace(trimmed)
	if len(trimmed) == 0 {
		o.state.setOutcome(telemetry.Incomplete, reasonEmptyBody)
		return
	}
	if trimmed[0] != '{' {
		o.state.setOutcome(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	o.state.handleJSON(trimmed)
}

// HasContent reports whether real generated output (text or tool) has been observed.
func (o *Observer) HasContent() bool {
	if o == nil {
		return false
	}
	return o.state.hasContent
}

// Result returns the final sanitized outcome and usage at EOF.
func (o *Observer) Result() Result {
	if o == nil || !o.state.supported {
		return Result{
			Outcome: telemetry.Incomplete,
			Reason:  reasonUnsupportedProtocol,
		}
	}
	if o.state.jsonMode {
		return o.state.finalize()
	}
	if !o.sse.hasPending() {
		return o.state.finalize()
	}
	finalState := o.state
	o.sse.flushEOF(finalState.handleEvent, func() {
		finalState.oversized = true
	})
	return finalState.finalize()
}

type observerState struct {
	protocol   string
	supported  bool
	jsonMode   bool
	outcome    string
	reason     string
	hasContent bool
	oversized  bool
	malformed  bool
	usage      usageSnapshot

	chatDone          bool
	chatFinishOutcome string
	chatFinishReason  string

	anthropicStop        bool
	anthropicStopOutcome string
	anthropicStopReason  string
	anthropicUsage       anthropicUsageState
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

func (s *observerState) setOutcome(outcome, reason string) {
	if outcomeRank(outcome) > outcomeRank(s.outcome) {
		s.outcome = outcome
		s.reason = reason
	}
}

func (s *observerState) recordChatFinish(outcome, reason string) {
	if outcome == telemetry.Failed {
		s.setOutcome(telemetry.Failed, reason)
		return
	}
	if outcomeRank(outcome) > outcomeRank(s.chatFinishOutcome) {
		s.chatFinishOutcome = outcome
		s.chatFinishReason = reason
	}
}

func (s *observerState) recordAnthropicStop(outcome, reason string) {
	if outcome == telemetry.Failed {
		s.setOutcome(telemetry.Failed, reason)
		return
	}
	if outcomeRank(outcome) > outcomeRank(s.anthropicStopOutcome) {
		s.anthropicStopOutcome = outcome
		s.anthropicStopReason = reason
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

func (s *observerState) finalize() Result {
	if s.jsonMode {
		outcome := s.outcome
		reason := s.reason
		if outcome == "" {
			outcome = telemetry.Incomplete
			reason = reasonMissingTerminal
		}
		return Result{
			Outcome: outcome,
			Reason:  reason,
			Usage:   s.usage.toTelemetry(),
		}
	}

	switch s.protocol {
	case protocolChatCompletions:
		if s.outcome == telemetry.Failed {
			return Result{Outcome: s.outcome, Reason: s.reason, Usage: s.usage.toTelemetry()}
		}
		if !s.chatDone {
			return s.incompleteEOF()
		}
		if s.chatFinishOutcome != "" {
			return Result{Outcome: s.chatFinishOutcome, Reason: s.chatFinishReason, Usage: s.usage.toTelemetry()}
		}
		return Result{Outcome: telemetry.Completed, Reason: reasonDone, Usage: s.usage.toTelemetry()}

	case protocolAnthropic:
		if s.outcome == telemetry.Failed {
			return Result{Outcome: s.outcome, Reason: s.reason, Usage: s.usage.toTelemetry()}
		}
		if !s.anthropicStop {
			return s.incompleteEOF()
		}
		if s.anthropicStopOutcome != "" {
			return Result{Outcome: s.anthropicStopOutcome, Reason: s.anthropicStopReason, Usage: s.usage.toTelemetry()}
		}
		return Result{Outcome: telemetry.Completed, Reason: reasonMessageStop, Usage: s.usage.toTelemetry()}

	default:
		if s.outcome != "" {
			return Result{Outcome: s.outcome, Reason: s.reason, Usage: s.usage.toTelemetry()}
		}
		return s.incompleteEOF()
	}
}

func (s *observerState) incompleteEOF() Result {
	reason := reasonMissingTerminal
	switch {
	case s.oversized:
		reason = reasonEventTooLarge
	case s.malformed:
		reason = reasonInvalidJSON
	}
	return Result{
		Outcome: telemetry.Incomplete,
		Reason:  reason,
		Usage:   s.usage.toTelemetry(),
	}
}
