package observe

import (
	"bytes"
	"encoding/json"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func jsonNonEmptyString(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	if len(b) < 2 || b[0] != '"' {
		return false
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return false
	}
	return s != ""
}

// --- OpenAI Responses ---

type responsesUsage struct {
	InputTokens        tokenCount `json:"input_tokens"`
	OutputTokens       tokenCount `json:"output_tokens"`
	TotalTokens        tokenCount `json:"total_tokens"`
	InputTokensDetails *struct {
		CachedTokens tokenCount `json:"cached_tokens"`
	} `json:"input_tokens_details"`
}

type responsesIncompleteDetails struct {
	Reason string `json:"reason"`
}

type responsesOutputItem struct {
	Type      string          `json:"type"`
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	Content   []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
}

type responsesObject struct {
	Status            string                      `json:"status"`
	Error             json.RawMessage             `json:"error"`
	IncompleteDetails *responsesIncompleteDetails `json:"incomplete_details"`
	Output            []responsesOutputItem       `json:"output"`
	OutputText        json.RawMessage             `json:"output_text"`
	Usage             *responsesUsage             `json:"usage"`
}

type responsesEvent struct {
	Type      string               `json:"type"`
	Error     json.RawMessage      `json:"error"`
	Response  *responsesObject     `json:"response"`
	Delta     json.RawMessage      `json:"delta"`
	Text      json.RawMessage      `json:"text"`
	Refusal   json.RawMessage      `json:"refusal"`
	Arguments json.RawMessage      `json:"arguments"`
	Input     json.RawMessage      `json:"input"`
	Item      *responsesOutputItem `json:"item"`
	Part      *struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"part"`
}

func (s *observerState) handleResponsesEvent(event string, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		}
		return
	}
	if bytes.Equal(trimmed, []byte("[DONE]")) {
		return
	}
	if trimmed[0] != '{' {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	var ev responsesEvent
	if err := json.Unmarshal(trimmed, &ev); err != nil {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	if ev.Response != nil && ev.Response.Usage != nil {
		s.applyResponsesUsage(ev.Response.Usage)
	}

	evType := ev.Type
	if evType == "" {
		evType = event
	}

	if event == "error" || evType == "error" {
		s.setOutcome(telemetry.Failed, reasonStreamError)
		return
	}
	if hasErrorValue(ev.Error) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}
	if ev.Response != nil && hasErrorValue(ev.Response.Error) {
		if responsesObjectHasContent(ev.Response) {
			s.hasContent = true
		}
		s.setOutcome(telemetry.Failed, reasonResponseFailed)
		return
	}

	switch evType {
	case "response.failed":
		if ev.Response != nil && responsesObjectHasContent(ev.Response) {
			s.hasContent = true
		}
		s.setOutcome(telemetry.Failed, reasonResponseFailed)
	case "response.cancelled":
		if ev.Response != nil && responsesObjectHasContent(ev.Response) {
			s.hasContent = true
		}
		s.setOutcome(telemetry.Cancelled, reasonResponseCancelled)
	case "response.incomplete":
		if ev.Response != nil && responsesObjectHasContent(ev.Response) {
			s.hasContent = true
		}
		var details *responsesIncompleteDetails
		if ev.Response != nil {
			details = ev.Response.IncompleteDetails
		}
		s.setOutcome(telemetry.Incomplete, mapResponsesIncompleteReason(details))
	case "response.completed":
		if ev.Response != nil {
			if responsesObjectHasContent(ev.Response) {
				s.hasContent = true
			}
			s.applyResponsesStatus(ev.Response, true)
		} else {
			s.setOutcome(telemetry.Completed, reasonCompleted)
		}
	case "response.output_text.delta",
		"response.refusal.delta",
		"response.function_call_arguments.delta",
		"response.custom_tool_call_input.delta",
		"response.mcp_call_arguments.delta",
		"response.reasoning_summary_text.delta",
		"response.reasoning_text.delta":
		if jsonNonEmptyString(ev.Delta) {
			s.hasContent = true
		}
	case "response.output_text.done":
		if jsonNonEmptyString(ev.Text) {
			s.hasContent = true
		}
	case "response.refusal.done":
		if jsonNonEmptyString(ev.Refusal) {
			s.hasContent = true
		}
	case "response.function_call_arguments.done", "response.mcp_call_arguments.done":
		if jsonNonEmptyString(ev.Arguments) {
			s.hasContent = true
		}
	case "response.custom_tool_call_input.done":
		if jsonNonEmptyString(ev.Input) {
			s.hasContent = true
		}
	case "response.output_item.added", "response.output_item.done":
		if ev.Item != nil && responsesItemHasContent(ev.Item) {
			s.hasContent = true
		}
	case "response.content_part.added", "response.content_part.done":
		if ev.Part != nil && (ev.Part.Text != "" || ev.Part.Refusal != "") {
			s.hasContent = true
		}
	}
}

func (s *observerState) handleResponsesJSON(body []byte) {
	var resp responsesObject
	if err := json.Unmarshal(body, &resp); err != nil {
		s.setOutcome(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	if resp.Usage != nil {
		s.applyResponsesUsage(resp.Usage)
	}
	if responsesObjectHasContent(&resp) {
		s.hasContent = true
	}
	if hasErrorValue(resp.Error) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}
	s.applyResponsesStatus(&resp, true)
}

func (s *observerState) applyResponsesStatus(resp *responsesObject, allowEmptyCompleted bool) {
	if hasErrorValue(resp.Error) {
		s.setOutcome(telemetry.Failed, reasonResponseFailed)
		return
	}
	switch resp.Status {
	case "completed":
		s.setOutcome(telemetry.Completed, reasonCompleted)
	case "":
		if allowEmptyCompleted {
			s.setOutcome(telemetry.Completed, reasonCompleted)
		}
	case "failed":
		s.setOutcome(telemetry.Failed, reasonResponseFailed)
	case "incomplete":
		s.setOutcome(telemetry.Incomplete, mapResponsesIncompleteReason(resp.IncompleteDetails))
	case "cancelled":
		s.setOutcome(telemetry.Cancelled, reasonResponseCancelled)
	case "in_progress", "queued":
		s.setOutcome(telemetry.Incomplete, reasonResponseIncomplete)
	default:
		s.setOutcome(telemetry.Incomplete, reasonUnknownStatus)
	}
}

func (s *observerState) applyResponsesUsage(u *responsesUsage) {
	var cached tokenCount
	if u.InputTokensDetails != nil {
		cached = u.InputTokensDetails.CachedTokens
	}
	s.usage.replace(u.InputTokens, u.OutputTokens, u.TotalTokens, cached)
}

func mapResponsesIncompleteReason(d *responsesIncompleteDetails) string {
	if d == nil {
		return reasonResponseIncomplete
	}
	switch d.Reason {
	case "max_output_tokens":
		return reasonMaxOutputTokens
	case "content_filter":
		return reasonContentFilter
	default:
		return reasonResponseIncomplete
	}
}

func responsesObjectHasContent(resp *responsesObject) bool {
	if jsonNonEmptyString(resp.OutputText) {
		return true
	}
	for i := range resp.Output {
		if responsesItemHasContent(&resp.Output[i]) {
			return true
		}
	}
	return false
}

func responsesItemHasContent(item *responsesOutputItem) bool {
	switch item.Type {
	case "function_call", "custom_tool_call", "mcp_call":
		return item.Name != "" || item.CallID != "" || jsonNonEmptyString(item.Arguments) || jsonNonEmptyString(item.Input)
	case "reasoning":
		for i := range item.Summary {
			if item.Summary[i].Text != "" {
				return true
			}
		}
		return false
	default:
		for i := range item.Content {
			if item.Content[i].Text != "" || item.Content[i].Refusal != "" {
				return true
			}
		}
		return false
	}
}

// --- OpenAI Chat Completions ---

type chatUsage struct {
	PromptTokens        tokenCount `json:"prompt_tokens"`
	CompletionTokens    tokenCount `json:"completion_tokens"`
	TotalTokens         tokenCount `json:"total_tokens"`
	PromptCacheHit      tokenCount `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails *struct {
		CachedTokens tokenCount `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

type chatToolCall struct {
	ID       string `json:"id"`
	Function *struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatContentCarrier struct {
	Content          json.RawMessage   `json:"content"`
	Refusal          json.RawMessage   `json:"refusal"`
	ReasoningContent json.RawMessage   `json:"reasoning_content"`
	Reasoning        json.RawMessage   `json:"reasoning"`
	ToolCalls        []chatToolCall    `json:"tool_calls"`
	FunctionCall     *chatFunctionCall `json:"function_call"`
}

type chatChoice struct {
	FinishReason string              `json:"finish_reason"`
	Delta        *chatContentCarrier `json:"delta"`
	Message      *chatContentCarrier `json:"message"`
}

type chatPayload struct {
	Error   json.RawMessage `json:"error"`
	Choices []chatChoice    `json:"choices"`
	Usage   *chatUsage      `json:"usage"`
}

func (s *observerState) handleChatEvent(event string, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		}
		return
	}
	if bytes.Equal(trimmed, []byte("[DONE]")) {
		s.chatDone = true
		return
	}
	if trimmed[0] != '{' {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	var chunk chatPayload
	if err := json.Unmarshal(trimmed, &chunk); err != nil {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	if chunk.Usage != nil {
		s.applyChatUsage(chunk.Usage)
	}
	if event == "error" {
		s.setOutcome(telemetry.Failed, reasonStreamError)
		return
	}
	if hasErrorValue(chunk.Error) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}

	for i := range chunk.Choices {
		ch := &chunk.Choices[i]
		if chatCarrierHasContent(ch.Delta) || chatCarrierHasContent(ch.Message) {
			s.hasContent = true
		}
		if out, rsn, ok := mapChatFinishReason(ch.FinishReason); ok {
			s.recordChatFinish(out, rsn)
		}
	}
}

func (s *observerState) handleChatJSON(body []byte) {
	var resp chatPayload
	if err := json.Unmarshal(body, &resp); err != nil {
		s.setOutcome(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	if resp.Usage != nil {
		s.applyChatUsage(resp.Usage)
	}
	if hasErrorValue(resp.Error) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}

	sawFinish := false
	for i := range resp.Choices {
		ch := &resp.Choices[i]
		if chatCarrierHasContent(ch.Message) || chatCarrierHasContent(ch.Delta) {
			s.hasContent = true
		}
		if out, rsn, ok := mapChatFinishReason(ch.FinishReason); ok {
			sawFinish = true
			s.setOutcome(out, rsn)
		}
	}
	if !sawFinish {
		s.setOutcome(telemetry.Completed, reasonCompleted)
	}
}

func (s *observerState) applyChatUsage(u *chatUsage) {
	var cached tokenCount
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens.state != countAbsent {
		cached = u.PromptTokensDetails.CachedTokens
	} else if u.PromptCacheHit.state != countAbsent {
		cached = u.PromptCacheHit
	}
	s.usage.replace(u.PromptTokens, u.CompletionTokens, u.TotalTokens, cached)
}

func mapChatFinishReason(raw string) (outcome, reason string, ok bool) {
	if raw == "" {
		return "", "", false
	}
	switch raw {
	case "stop":
		return telemetry.Completed, reasonStop, true
	case "tool_calls":
		return telemetry.Completed, reasonToolCalls, true
	case "function_call":
		return telemetry.Completed, reasonFunctionCall, true
	case "length":
		return telemetry.Incomplete, reasonLength, true
	case "content_filter":
		return telemetry.Incomplete, reasonContentFilter, true
	case "error":
		return telemetry.Failed, reasonFinishError, true
	default:
		return telemetry.Incomplete, reasonUnknownFinishReason, true
	}
}

func chatCarrierHasContent(c *chatContentCarrier) bool {
	if c == nil {
		return false
	}
	if chatContentHasData(c.Content) ||
		jsonNonEmptyString(c.Refusal) ||
		jsonNonEmptyString(c.ReasoningContent) ||
		jsonNonEmptyString(c.Reasoning) {
		return true
	}
	for i := range c.ToolCalls {
		tc := &c.ToolCalls[i]
		if tc.ID != "" {
			return true
		}
		if tc.Function != nil && (tc.Function.Name != "" || tc.Function.Arguments != "") {
			return true
		}
	}
	if c.FunctionCall != nil && (c.FunctionCall.Name != "" || c.FunctionCall.Arguments != "") {
		return true
	}
	return false
}

func chatContentHasData(raw json.RawMessage) bool {
	if jsonNonEmptyString(raw) {
		return true
	}
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || b[0] != '[' {
		return false
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &parts); err != nil {
		return false
	}
	for i := range parts {
		if parts[i].Text != "" {
			return true
		}
	}
	return false
}

// --- Anthropic Messages ---

type anthropicUsage struct {
	InputTokens              tokenCount `json:"input_tokens"`
	CacheCreationInputTokens tokenCount `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     tokenCount `json:"cache_read_input_tokens"`
	OutputTokens             tokenCount `json:"output_tokens"`
	TotalTokens              tokenCount `json:"total_tokens"`
}

type anthropicContentBlock struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	Thinking string `json:"thinking"`
}

type anthropicMessage struct {
	Type       string                  `json:"type"`
	Error      json.RawMessage         `json:"error"`
	StopReason string                  `json:"stop_reason"`
	Content    []anthropicContentBlock `json:"content"`
	Usage      *anthropicUsage         `json:"usage"`
}

type anthropicDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	PartialJSON string `json:"partial_json"`
	Thinking    string `json:"thinking"`
	StopReason  string `json:"stop_reason"`
}

type anthropicEvent struct {
	Type         string                 `json:"type"`
	Error        json.RawMessage        `json:"error"`
	Message      *anthropicMessage      `json:"message"`
	ContentBlock *anthropicContentBlock `json:"content_block"`
	Delta        *anthropicDelta        `json:"delta"`
	Usage        *anthropicUsage        `json:"usage"`
}

func (s *observerState) handleAnthropicEvent(event string, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		}
		return
	}
	if trimmed[0] != '{' {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	var ev anthropicEvent
	if err := json.Unmarshal(trimmed, &ev); err != nil {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	if ev.Message != nil && ev.Message.Usage != nil {
		s.applyAnthropicUsage(ev.Message.Usage)
	}
	if ev.Usage != nil {
		s.applyAnthropicUsage(ev.Usage)
	}

	evType := ev.Type
	if evType == "" {
		evType = event
	}

	if event == "error" || evType == "error" {
		s.setOutcome(telemetry.Failed, reasonStreamError)
		return
	}
	if hasErrorValue(ev.Error) || (ev.Message != nil && hasErrorValue(ev.Message.Error)) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}

	switch evType {
	case "ping":
		return
	case "message_start":
		if ev.Message != nil {
			for i := range ev.Message.Content {
				if anthropicBlockHasContent(&ev.Message.Content[i]) {
					s.hasContent = true
				}
			}
			if out, rsn, ok := mapAnthropicStopReason(ev.Message.StopReason); ok {
				s.recordAnthropicStop(out, rsn)
			}
		}
	case "content_block_start":
		if anthropicBlockHasContent(ev.ContentBlock) {
			s.hasContent = true
		}
	case "content_block_delta":
		if anthropicDeltaHasContent(ev.Delta) {
			s.hasContent = true
		}
	case "message_delta":
		if ev.Delta != nil {
			if out, rsn, ok := mapAnthropicStopReason(ev.Delta.StopReason); ok {
				s.recordAnthropicStop(out, rsn)
			}
		}
	case "message_stop":
		s.anthropicStop = true
	}
}

func (s *observerState) handleAnthropicJSON(body []byte) {
	var msg anthropicMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		s.setOutcome(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	if msg.Usage != nil {
		s.applyAnthropicUsage(msg.Usage)
	}
	if msg.Type == "error" || hasErrorValue(msg.Error) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}
	for i := range msg.Content {
		if anthropicBlockHasContent(&msg.Content[i]) {
			s.hasContent = true
		}
	}
	if out, rsn, ok := mapAnthropicStopReason(msg.StopReason); ok {
		s.setOutcome(out, rsn)
		return
	}
	s.setOutcome(telemetry.Completed, reasonCompleted)
}

func (s *observerState) applyAnthropicUsage(u *anthropicUsage) {
	s.anthropicUsage.apply(
		&s.usage,
		u.InputTokens,
		u.CacheCreationInputTokens,
		u.CacheReadInputTokens,
		u.OutputTokens,
		u.TotalTokens,
	)
}

func mapAnthropicStopReason(raw string) (outcome, reason string, ok bool) {
	if raw == "" {
		return "", "", false
	}
	switch raw {
	case "end_turn":
		return telemetry.Completed, reasonEndTurn, true
	case "tool_use":
		return telemetry.Completed, reasonToolUse, true
	case "stop_sequence":
		return telemetry.Completed, reasonStopSequence, true
	case "max_tokens", "model_context_window_exceeded":
		return telemetry.Incomplete, reasonMaxTokens, true
	case "refusal":
		return telemetry.Incomplete, reasonRefusal, true
	case "pause_turn":
		return telemetry.Incomplete, reasonPauseTurn, true
	default:
		return telemetry.Incomplete, reasonUnknownFinishReason, true
	}
}

func anthropicBlockHasContent(b *anthropicContentBlock) bool {
	if b == nil {
		return false
	}
	switch b.Type {
	case "tool_use", "server_tool_use", "mcp_tool_use":
		return b.Name != "" || b.ID != ""
	case "text":
		return b.Text != ""
	case "thinking":
		return b.Thinking != ""
	default:
		return b.Text != "" || b.Thinking != ""
	}
}

func anthropicDeltaHasContent(d *anthropicDelta) bool {
	if d == nil {
		return false
	}
	switch d.Type {
	case "text_delta":
		return d.Text != ""
	case "input_json_delta":
		return d.PartialJSON != ""
	case "thinking_delta":
		return d.Thinking != ""
	case "signature_delta":
		return false
	default:
		return d.Text != "" || d.PartialJSON != "" || d.Thinking != ""
	}
}

// --- Gemini generateContent ---

type geminiUsageMetadata struct {
	PromptTokenCount        tokenCount `json:"promptTokenCount"`
	CandidatesTokenCount    tokenCount `json:"candidatesTokenCount"`
	TotalTokenCount         tokenCount `json:"totalTokenCount"`
	CachedContentTokenCount tokenCount `json:"cachedContentTokenCount"`
}

type geminiPart struct {
	Text           string          `json:"text"`
	FunctionCall   json.RawMessage `json:"functionCall"`
	ExecutableCode json.RawMessage `json:"executableCode"`
	InlineData     json.RawMessage `json:"inlineData"`
	FileData       json.RawMessage `json:"fileData"`
}

type geminiCandidate struct {
	FinishReason string `json:"finishReason"`
	Content      *struct {
		Parts []geminiPart `json:"parts"`
	} `json:"content"`
}

type geminiPromptFeedback struct {
	BlockReason string `json:"blockReason"`
}

type geminiResponse struct {
	Error          json.RawMessage       `json:"error"`
	Candidates     []geminiCandidate     `json:"candidates"`
	PromptFeedback *geminiPromptFeedback `json:"promptFeedback"`
	UsageMetadata  *geminiUsageMetadata  `json:"usageMetadata"`
}

func (s *observerState) handleGeminiEvent(event string, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		}
		return
	}
	if trimmed[0] != '{' {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	var resp geminiResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		if event == "error" {
			s.setOutcome(telemetry.Failed, reasonStreamError)
		} else {
			s.malformed = true
		}
		return
	}

	s.applyGeminiResponse(&resp, event == "error", false)
}

func (s *observerState) handleGeminiJSON(body []byte) {
	var resp geminiResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		s.setOutcome(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	s.applyGeminiResponse(&resp, false, true)
}

func (s *observerState) applyGeminiResponse(resp *geminiResponse, isErrorEvent, allowImplicitCompleted bool) {
	if resp.UsageMetadata != nil {
		s.usage.replace(
			resp.UsageMetadata.PromptTokenCount,
			resp.UsageMetadata.CandidatesTokenCount,
			resp.UsageMetadata.TotalTokenCount,
			resp.UsageMetadata.CachedContentTokenCount,
		)
	}
	if isErrorEvent {
		s.setOutcome(telemetry.Failed, reasonStreamError)
		return
	}
	if hasErrorValue(resp.Error) {
		s.setOutcome(telemetry.Failed, reasonUpstreamError)
		return
	}

	sawTerminal := false
	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" && resp.PromptFeedback.BlockReason != "BLOCK_REASON_UNSPECIFIED" {
		sawTerminal = true
		s.setOutcome(telemetry.Incomplete, reasonPromptBlocked)
	}

	for i := range resp.Candidates {
		cand := &resp.Candidates[i]
		if cand.Content != nil {
			for j := range cand.Content.Parts {
				if geminiPartHasContent(&cand.Content.Parts[j]) {
					s.hasContent = true
				}
			}
		}
		if out, rsn, ok := mapGeminiFinishReason(cand.FinishReason); ok {
			sawTerminal = true
			s.setOutcome(out, rsn)
		}
	}

	if allowImplicitCompleted && !sawTerminal {
		s.setOutcome(telemetry.Completed, reasonCompleted)
	}
}

func mapGeminiFinishReason(raw string) (outcome, reason string, ok bool) {
	switch raw {
	case "", "FINISH_REASON_UNSPECIFIED":
		return "", "", false
	case "STOP":
		return telemetry.Completed, reasonStop, true
	case "MAX_TOKENS":
		return telemetry.Incomplete, reasonMaxTokens, true
	case "SAFETY":
		return telemetry.Incomplete, reasonSafety, true
	case "RECITATION":
		return telemetry.Incomplete, reasonRecitation, true
	case "PROHIBITED_CONTENT", "IMAGE_PROHIBITED_CONTENT":
		return telemetry.Incomplete, reasonProhibitedContent, true
	case "BLOCKLIST":
		return telemetry.Incomplete, reasonBlocklist, true
	case "SPII":
		return telemetry.Incomplete, reasonSPII, true
	case "IMAGE_SAFETY":
		return telemetry.Incomplete, reasonImageSafety, true
	case "LANGUAGE":
		return telemetry.Incomplete, reasonLanguage, true
	case "NO_IMAGE":
		return telemetry.Incomplete, reasonNoImage, true
	case "OTHER":
		return telemetry.Incomplete, reasonOther, true
	case "MALFORMED_FUNCTION_CALL":
		return telemetry.Failed, reasonMalformedFunctionCall, true
	case "UNEXPECTED_TOOL_CALL":
		return telemetry.Failed, reasonUnexpectedToolCall, true
	case "TOO_MANY_TOOL_CALLS":
		return telemetry.Failed, reasonTooManyToolCalls, true
	default:
		return telemetry.Incomplete, reasonUnknownFinishReason, true
	}
}

func geminiPartHasContent(p *geminiPart) bool {
	return p.Text != "" ||
		hasJSONValue(p.FunctionCall) ||
		hasJSONValue(p.ExecutableCode) ||
		hasJSONValue(p.InlineData) ||
		hasJSONValue(p.FileData)
}
