package observe

import (
	"bytes"
	"encoding/json"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

const (
	maxArrayElems    = 64
	maxContentProbes = 64
)

// jsonString decodes short JSON enum strings without failing on non-string values.
type jsonString string

func (s *jsonString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '"' {
		return nil
	}
	if len(b) > 256 {
		*s = "?"
		return nil
	}
	var v string
	if json.Unmarshal(b, &v) == nil {
		*s = jsonString(v)
	}
	return nil
}

func jsonNonEmptyString(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 2 && b[0] == '"' && b[len(b)-1] == '"'
}

func hasJSONValue(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && !bytes.Equal(b, []byte("null"))
}

func hasErrorValue(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 &&
		!bytes.Equal(b, []byte("null")) &&
		!bytes.Equal(b, []byte("false")) &&
		!bytes.Equal(b, []byte(`""`))
}

func unmarshalObject(raw json.RawMessage, dst any) bool {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || b[0] != '{' {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}

func walkJSONArray(raw json.RawMessage, limit int, fn func(idx int, elem json.RawMessage) bool) (truncated, ok bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || b[0] != '[' {
		return false, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		return false, false
	}
	var elem json.RawMessage
	for i := 0; dec.More(); i++ {
		if i >= limit {
			return true, true
		}
		elem = elem[:0]
		if err := dec.Decode(&elem); err != nil {
			return false, false
		}
		if fn(i, elem) {
			return false, true
		}
	}
	return false, true
}

func probeArray(raw json.RawMessage, budget *int, fn func(elem json.RawMessage) bool) bool {
	if *budget <= 0 {
		return false
	}
	found := false
	walkJSONArray(raw, *budget, func(_ int, elem json.RawMessage) bool {
		*budget--
		if fn(elem) {
			found = true
			return true
		}
		return *budget <= 0
	})
	return found
}

var chatFinishReasons = map[string]verdict{
	"stop":                         {telemetry.Completed, reasonStop},
	"tool_calls":                   {telemetry.Completed, "tool_calls"},
	"function_call":                {telemetry.Completed, "function_call"},
	"length":                       {telemetry.Incomplete, "length"},
	"content_filter":               {telemetry.Incomplete, "content_filter"},
	"error":                        {telemetry.Failed, "finish_error"},
	"insufficient_system_resource": {telemetry.Failed, "insufficient_system_resource"},
	"aborted":                      {telemetry.Failed, "aborted"},
}

var anthropicStopReasons = map[string]verdict{
	"end_turn":                      {telemetry.Completed, "end_turn"},
	"tool_use":                      {telemetry.Completed, "tool_use"},
	"stop_sequence":                 {telemetry.Completed, "stop_sequence"},
	"max_tokens":                    {telemetry.Incomplete, "max_tokens"},
	"model_context_window_exceeded": {telemetry.Incomplete, "max_tokens"},
	"refusal":                       {telemetry.Incomplete, "refusal"},
	"pause_turn":                    {telemetry.Incomplete, "pause_turn"},
}

var geminiFinishReasons = map[string]verdict{
	"STOP":                     {telemetry.Completed, reasonStop},
	"MAX_TOKENS":               {telemetry.Incomplete, "max_tokens"},
	"SAFETY":                   {telemetry.Incomplete, "safety"},
	"RECITATION":               {telemetry.Incomplete, "recitation"},
	"PROHIBITED_CONTENT":       {telemetry.Incomplete, "prohibited_content"},
	"IMAGE_PROHIBITED_CONTENT": {telemetry.Incomplete, "prohibited_content"},
	"BLOCKLIST":                {telemetry.Incomplete, "blocklist"},
	"SPII":                     {telemetry.Incomplete, "spii"},
	"IMAGE_SAFETY":             {telemetry.Incomplete, "image_safety"},
	"LANGUAGE":                 {telemetry.Incomplete, "language"},
	"NO_IMAGE":                 {telemetry.Incomplete, "no_image"},
	"OTHER":                    {telemetry.Incomplete, "other"},
	"MALFORMED_FUNCTION_CALL":  {telemetry.Failed, "malformed_function_call"},
	"UNEXPECTED_TOOL_CALL":     {telemetry.Failed, "unexpected_tool_call"},
	"TOO_MANY_TOOL_CALLS":      {telemetry.Failed, "too_many_tool_calls"},
}

func mapReason(table map[string]verdict, raw jsonString) (verdict, bool) {
	if raw == "" {
		return verdict{}, false
	}
	if v, ok := table[string(raw)]; ok {
		return v, true
	}
	return verdict{telemetry.Incomplete, reasonUnknownFinishReason}, true
}

// --- OpenAI Responses ---

type responsesObject struct {
	Status            jsonString      `json:"status"`
	Error             json.RawMessage `json:"error"`
	IncompleteDetails json.RawMessage `json:"incomplete_details"`
	Output            json.RawMessage `json:"output"`
	OutputText        json.RawMessage `json:"output_text"`
	Usage             json.RawMessage `json:"usage"`
}

type responsesEvent struct {
	Type      jsonString      `json:"type"`
	Error     json.RawMessage `json:"error"`
	Response  json.RawMessage `json:"response"`
	Delta     json.RawMessage `json:"delta"`
	Text      json.RawMessage `json:"text"`
	Refusal   json.RawMessage `json:"refusal"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	Item      json.RawMessage `json:"item"`
	Part      json.RawMessage `json:"part"`
}

func (s *observerState) handleResponsesEvent(event string, data []byte) {
	switch event {
	case "error":
		s.verdict.raise(telemetry.Failed, reasonStreamError)
	case "response.failed":
		s.verdict.raise(telemetry.Failed, reasonResponseFailed)
	case "response.cancelled":
		s.verdict.raise(telemetry.Cancelled, reasonResponseCancelled)
	case "response.incomplete":
		defer s.verdict.raise(telemetry.Incomplete, reasonResponseIncomplete)
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("[DONE]")) {
		return
	}
	if trimmed[0] != '{' {
		s.malformed = true
		return
	}

	var ev responsesEvent
	if json.Unmarshal(trimmed, &ev) != nil {
		s.malformed = true
		return
	}

	var resp responsesObject
	hasResp := unmarshalObject(ev.Response, &resp)
	if hasResp {
		s.applyResponsesUsage(resp.Usage)
	}

	evType := string(ev.Type)
	if evType == "" {
		evType = event
	}
	if event == "error" || evType == "error" {
		s.verdict.raise(telemetry.Failed, reasonStreamError)
		return
	}
	if hasErrorValue(ev.Error) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}
	if hasResp && hasErrorValue(resp.Error) {
		if !s.hasContent && responsesObjectHasContent(&resp) {
			s.hasContent = true
		}
		s.verdict.raise(telemetry.Failed, reasonResponseFailed)
		return
	}

	switch evType {
	case "response.failed":
		if hasResp && !s.hasContent && responsesObjectHasContent(&resp) {
			s.hasContent = true
		}
		s.verdict.raise(telemetry.Failed, reasonResponseFailed)
	case "response.cancelled":
		if hasResp && !s.hasContent && responsesObjectHasContent(&resp) {
			s.hasContent = true
		}
		s.verdict.raise(telemetry.Cancelled, reasonResponseCancelled)
	case "response.incomplete":
		if hasResp && !s.hasContent && responsesObjectHasContent(&resp) {
			s.hasContent = true
		}
		s.verdict.raise(telemetry.Incomplete, mapResponsesIncompleteReason(resp.IncompleteDetails))
	case "response.completed":
		if hasResp {
			if !s.hasContent && responsesObjectHasContent(&resp) {
				s.hasContent = true
			}
			s.applyResponsesStatus(&resp, true)
		} else if hasJSONValue(ev.Response) {
			s.malformed = true
		} else {
			s.verdict.raise(telemetry.Completed, reasonCompleted)
		}
	case "response.output_text.delta",
		"response.refusal.delta",
		"response.function_call_arguments.delta",
		"response.custom_tool_call_input.delta",
		"response.mcp_call_arguments.delta",
		"response.reasoning_summary_text.delta",
		"response.reasoning_text.delta":
		if !s.hasContent && jsonNonEmptyString(ev.Delta) {
			s.hasContent = true
		}
	case "response.output_text.done":
		if !s.hasContent && jsonNonEmptyString(ev.Text) {
			s.hasContent = true
		}
	case "response.refusal.done":
		if !s.hasContent && jsonNonEmptyString(ev.Refusal) {
			s.hasContent = true
		}
	case "response.function_call_arguments.done", "response.mcp_call_arguments.done":
		if !s.hasContent && jsonNonEmptyString(ev.Arguments) {
			s.hasContent = true
		}
	case "response.custom_tool_call_input.done":
		if !s.hasContent && jsonNonEmptyString(ev.Input) {
			s.hasContent = true
		}
	case "response.output_item.added", "response.output_item.done":
		if !s.hasContent {
			budget := maxContentProbes
			if responsesItemHasContent(ev.Item, &budget) {
				s.hasContent = true
			}
		}
	case "response.content_part.added", "response.content_part.done":
		if !s.hasContent && responsesPartHasContent(ev.Part) {
			s.hasContent = true
		}
	}
}

func (s *observerState) handleResponsesJSON(body []byte) {
	var resp responsesObject
	if json.Unmarshal(body, &resp) != nil {
		s.verdict.raise(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	s.applyResponsesUsage(resp.Usage)
	if responsesObjectHasContent(&resp) {
		s.hasContent = true
	}
	if hasErrorValue(resp.Error) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}
	s.applyResponsesStatus(&resp, s.hasContent)
}

func (s *observerState) applyResponsesStatus(resp *responsesObject, allowEmptyCompleted bool) {
	if hasErrorValue(resp.Error) {
		s.verdict.raise(telemetry.Failed, reasonResponseFailed)
		return
	}
	switch resp.Status {
	case "completed":
		s.verdict.raise(telemetry.Completed, reasonCompleted)
	case "":
		if allowEmptyCompleted {
			s.verdict.raise(telemetry.Completed, reasonCompleted)
		}
	case "failed":
		s.verdict.raise(telemetry.Failed, reasonResponseFailed)
	case "incomplete":
		s.verdict.raise(telemetry.Incomplete, mapResponsesIncompleteReason(resp.IncompleteDetails))
	case "cancelled":
		s.verdict.raise(telemetry.Cancelled, reasonResponseCancelled)
	case "in_progress", "queued":
		s.verdict.raise(telemetry.Incomplete, reasonResponseIncomplete)
	default:
		s.verdict.raise(telemetry.Incomplete, reasonUnknownStatus)
	}
}

func (s *observerState) applyResponsesUsage(raw json.RawMessage) {
	var u struct {
		InputTokens        tokenCount      `json:"input_tokens"`
		OutputTokens       tokenCount      `json:"output_tokens"`
		TotalTokens        tokenCount      `json:"total_tokens"`
		InputTokensDetails json.RawMessage `json:"input_tokens_details"`
	}
	if !unmarshalObject(raw, &u) {
		return
	}
	var details struct {
		CachedTokens tokenCount `json:"cached_tokens"`
	}
	unmarshalObject(u.InputTokensDetails, &details)
	s.usage.replace(u.InputTokens, u.OutputTokens, u.TotalTokens, details.CachedTokens)
}

func mapResponsesIncompleteReason(raw json.RawMessage) string {
	var d struct {
		Reason jsonString `json:"reason"`
	}
	if !unmarshalObject(raw, &d) {
		return reasonResponseIncomplete
	}
	switch d.Reason {
	case "max_output_tokens":
		return "max_output_tokens"
	case "content_filter":
		return "content_filter"
	default:
		return reasonResponseIncomplete
	}
}

func responsesObjectHasContent(resp *responsesObject) bool {
	if jsonNonEmptyString(resp.OutputText) {
		return true
	}
	budget := maxContentProbes
	return probeArray(resp.Output, &budget, func(elem json.RawMessage) bool {
		return responsesItemHasContent(elem, &budget)
	})
}

func responsesItemHasContent(raw json.RawMessage, budget *int) bool {
	var item struct {
		Type      jsonString      `json:"type"`
		CallID    json.RawMessage `json:"call_id"`
		Name      json.RawMessage `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
		Content   json.RawMessage `json:"content"`
		Summary   json.RawMessage `json:"summary"`
	}
	if !unmarshalObject(raw, &item) {
		return false
	}
	switch item.Type {
	case "function_call", "custom_tool_call", "mcp_call":
		return jsonNonEmptyString(item.Name) || jsonNonEmptyString(item.CallID) ||
			jsonNonEmptyString(item.Arguments) || jsonNonEmptyString(item.Input)
	case "reasoning":
		return probeArray(item.Summary, budget, responsesPartHasContent)
	default:
		return probeArray(item.Content, budget, responsesPartHasContent)
	}
}

func responsesPartHasContent(raw json.RawMessage) bool {
	var part struct {
		Text    json.RawMessage `json:"text"`
		Refusal json.RawMessage `json:"refusal"`
	}
	return unmarshalObject(raw, &part) && (jsonNonEmptyString(part.Text) || jsonNonEmptyString(part.Refusal))
}

// --- OpenAI / DeepSeek Chat Completions ---

type chatPayload struct {
	Error   json.RawMessage `json:"error"`
	Choices json.RawMessage `json:"choices"`
	Usage   json.RawMessage `json:"usage"`
}

type chatChoice struct {
	FinishReason jsonString      `json:"finish_reason"`
	Delta        json.RawMessage `json:"delta"`
	Message      json.RawMessage `json:"message"`
}

func (s *observerState) handleChatEvent(event string, data []byte) {
	if event == "error" {
		s.verdict.raise(telemetry.Failed, reasonStreamError)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return
	}
	if bytes.Equal(trimmed, []byte("[DONE]")) {
		if event != "error" {
			s.sawDone = true
		}
		return
	}
	if trimmed[0] != '{' {
		s.malformed = true
		return
	}

	var chunk chatPayload
	if json.Unmarshal(trimmed, &chunk) != nil {
		s.malformed = true
		return
	}
	s.applyChatUsage(chunk.Usage)
	if event == "error" {
		return
	}
	if hasErrorValue(chunk.Error) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}

	truncated, _ := walkJSONArray(chunk.Choices, maxArrayElems, func(_ int, elem json.RawMessage) bool {
		var ch chatChoice
		if !unmarshalObject(elem, &ch) {
			return false
		}
		if !s.hasContent && (chatCarrierHasContent(ch.Delta) || chatCarrierHasContent(ch.Message)) {
			s.hasContent = true
		}
		if v, ok := mapReason(chatFinishReasons, ch.FinishReason); ok {
			s.recordPending(v)
		}
		return false
	})
	if truncated {
		s.recordPending(verdict{telemetry.Incomplete, reasonEventTooLarge})
	}
}

func (s *observerState) handleChatJSON(body []byte) {
	var resp chatPayload
	if json.Unmarshal(body, &resp) != nil {
		s.verdict.raise(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	s.applyChatUsage(resp.Usage)
	if hasErrorValue(resp.Error) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}

	sawFinish := false
	truncated, _ := walkJSONArray(resp.Choices, maxArrayElems, func(_ int, elem json.RawMessage) bool {
		var ch chatChoice
		if !unmarshalObject(elem, &ch) {
			return false
		}
		if !s.hasContent && (chatCarrierHasContent(ch.Message) || chatCarrierHasContent(ch.Delta)) {
			s.hasContent = true
		}
		if v, ok := mapReason(chatFinishReasons, ch.FinishReason); ok {
			sawFinish = true
			s.verdict.raise(v.kind, v.reason)
		}
		return false
	})
	if truncated {
		s.verdict.raise(telemetry.Incomplete, reasonBodyTooLarge)
	}
	if !sawFinish && s.hasContent {
		s.verdict.raise(telemetry.Completed, reasonCompleted)
	}
}

func (s *observerState) applyChatUsage(raw json.RawMessage) {
	var u struct {
		PromptTokens        tokenCount      `json:"prompt_tokens"`
		CompletionTokens    tokenCount      `json:"completion_tokens"`
		TotalTokens         tokenCount      `json:"total_tokens"`
		PromptCacheHit      tokenCount      `json:"prompt_cache_hit_tokens"`
		PromptTokensDetails json.RawMessage `json:"prompt_tokens_details"`
	}
	if !unmarshalObject(raw, &u) {
		return
	}
	var details struct {
		CachedTokens tokenCount `json:"cached_tokens"`
	}
	unmarshalObject(u.PromptTokensDetails, &details)
	cached := details.CachedTokens
	if cached.state == countAbsent {
		cached = u.PromptCacheHit
	}
	s.usage.replace(u.PromptTokens, u.CompletionTokens, u.TotalTokens, cached)
}

func chatCarrierHasContent(raw json.RawMessage) bool {
	var c struct {
		Content          json.RawMessage `json:"content"`
		Refusal          json.RawMessage `json:"refusal"`
		ReasoningContent json.RawMessage `json:"reasoning_content"`
		Reasoning        json.RawMessage `json:"reasoning"`
		ToolCalls        json.RawMessage `json:"tool_calls"`
		FunctionCall     json.RawMessage `json:"function_call"`
	}
	if !unmarshalObject(raw, &c) {
		return false
	}
	if jsonNonEmptyString(c.Content) ||
		jsonNonEmptyString(c.Refusal) ||
		jsonNonEmptyString(c.ReasoningContent) ||
		jsonNonEmptyString(c.Reasoning) ||
		chatFunctionHasData(c.FunctionCall) {
		return true
	}
	budget := maxContentProbes
	if probeArray(c.Content, &budget, func(elem json.RawMessage) bool {
		var part struct {
			Text json.RawMessage `json:"text"`
		}
		return unmarshalObject(elem, &part) && jsonNonEmptyString(part.Text)
	}) {
		return true
	}
	return probeArray(c.ToolCalls, &budget, func(elem json.RawMessage) bool {
		var tc struct {
			ID       json.RawMessage `json:"id"`
			Function json.RawMessage `json:"function"`
		}
		return unmarshalObject(elem, &tc) && (jsonNonEmptyString(tc.ID) || chatFunctionHasData(tc.Function))
	})
}

func chatFunctionHasData(raw json.RawMessage) bool {
	var fn struct {
		Name      json.RawMessage `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	return unmarshalObject(raw, &fn) && (jsonNonEmptyString(fn.Name) || jsonNonEmptyString(fn.Arguments))
}

// --- Anthropic Messages ---

type anthropicMessage struct {
	Type       jsonString      `json:"type"`
	Error      json.RawMessage `json:"error"`
	StopReason jsonString      `json:"stop_reason"`
	Content    json.RawMessage `json:"content"`
	Usage      json.RawMessage `json:"usage"`
}

func (s *observerState) handleAnthropicEvent(event string, data []byte) {
	if event == "error" {
		s.verdict.raise(telemetry.Failed, reasonStreamError)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return
	}
	if trimmed[0] != '{' {
		s.malformed = true
		return
	}

	var ev struct {
		Type         jsonString      `json:"type"`
		Error        json.RawMessage `json:"error"`
		Message      json.RawMessage `json:"message"`
		ContentBlock json.RawMessage `json:"content_block"`
		Delta        json.RawMessage `json:"delta"`
		Usage        json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(trimmed, &ev) != nil {
		s.malformed = true
		return
	}

	var msg anthropicMessage
	hasMsg := unmarshalObject(ev.Message, &msg)
	if hasMsg {
		s.applyAnthropicUsage(msg.Usage)
	}
	s.applyAnthropicUsage(ev.Usage)

	evType := string(ev.Type)
	if evType == "" {
		evType = event
	}
	if event == "error" || evType == "error" {
		s.verdict.raise(telemetry.Failed, reasonStreamError)
		return
	}
	if hasErrorValue(ev.Error) || (hasMsg && hasErrorValue(msg.Error)) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}

	switch evType {
	case "ping":
		return
	case "message_start":
		if hasMsg {
			if !s.hasContent {
				budget := maxContentProbes
				if probeArray(msg.Content, &budget, anthropicBlockHasContent) {
					s.hasContent = true
				}
			}
			if v, ok := mapReason(anthropicStopReasons, msg.StopReason); ok {
				s.recordPending(v)
			}
		}
	case "content_block_start":
		if !s.hasContent && anthropicBlockHasContent(ev.ContentBlock) {
			s.hasContent = true
		}
	case "content_block_delta":
		if !s.hasContent && anthropicDeltaHasContent(ev.Delta) {
			s.hasContent = true
		}
	case "message_delta":
		var d struct {
			StopReason jsonString `json:"stop_reason"`
		}
		if unmarshalObject(ev.Delta, &d) {
			if v, ok := mapReason(anthropicStopReasons, d.StopReason); ok {
				s.recordPending(v)
			}
		}
	case "message_stop":
		s.sawDone = true
	}
}

func (s *observerState) handleAnthropicJSON(body []byte) {
	var msg anthropicMessage
	if json.Unmarshal(body, &msg) != nil {
		s.verdict.raise(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	s.applyAnthropicUsage(msg.Usage)
	if msg.Type == "error" || hasErrorValue(msg.Error) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}
	budget := maxContentProbes
	if probeArray(msg.Content, &budget, anthropicBlockHasContent) {
		s.hasContent = true
	}
	if v, ok := mapReason(anthropicStopReasons, msg.StopReason); ok {
		s.verdict.raise(v.kind, v.reason)
		return
	}
	if s.hasContent {
		s.verdict.raise(telemetry.Completed, reasonCompleted)
	}
}

func (s *observerState) applyAnthropicUsage(raw json.RawMessage) {
	var u struct {
		InputTokens              tokenCount `json:"input_tokens"`
		CacheCreationInputTokens tokenCount `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     tokenCount `json:"cache_read_input_tokens"`
		OutputTokens             tokenCount `json:"output_tokens"`
		TotalTokens              tokenCount `json:"total_tokens"`
	}
	if !unmarshalObject(raw, &u) {
		return
	}
	s.anthropicUsage.apply(
		&s.usage,
		u.InputTokens,
		u.CacheCreationInputTokens,
		u.CacheReadInputTokens,
		u.OutputTokens,
		u.TotalTokens,
	)
}

func anthropicBlockHasContent(raw json.RawMessage) bool {
	var b struct {
		Type     jsonString      `json:"type"`
		ID       json.RawMessage `json:"id"`
		Name     json.RawMessage `json:"name"`
		Text     json.RawMessage `json:"text"`
		Thinking json.RawMessage `json:"thinking"`
	}
	if !unmarshalObject(raw, &b) {
		return false
	}
	switch b.Type {
	case "tool_use", "server_tool_use", "mcp_tool_use":
		return jsonNonEmptyString(b.Name) || jsonNonEmptyString(b.ID)
	case "text":
		return jsonNonEmptyString(b.Text)
	case "thinking":
		return jsonNonEmptyString(b.Thinking)
	default:
		return jsonNonEmptyString(b.Text) || jsonNonEmptyString(b.Thinking)
	}
}

func anthropicDeltaHasContent(raw json.RawMessage) bool {
	var d struct {
		Type        jsonString      `json:"type"`
		Text        json.RawMessage `json:"text"`
		PartialJSON json.RawMessage `json:"partial_json"`
		Thinking    json.RawMessage `json:"thinking"`
	}
	if !unmarshalObject(raw, &d) {
		return false
	}
	switch d.Type {
	case "text_delta":
		return jsonNonEmptyString(d.Text)
	case "input_json_delta":
		return jsonNonEmptyString(d.PartialJSON)
	case "thinking_delta":
		return jsonNonEmptyString(d.Thinking)
	case "signature_delta":
		return false
	default:
		return jsonNonEmptyString(d.Text) || jsonNonEmptyString(d.PartialJSON) || jsonNonEmptyString(d.Thinking)
	}
}

// --- Gemini generateContent ---

type geminiResponse struct {
	Error          json.RawMessage `json:"error"`
	Candidates     json.RawMessage `json:"candidates"`
	PromptFeedback json.RawMessage `json:"promptFeedback"`
	UsageMetadata  json.RawMessage `json:"usageMetadata"`
}

func (s *observerState) handleGeminiEvent(event string, data []byte) {
	if event == "error" {
		s.verdict.raise(telemetry.Failed, reasonStreamError)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return
	}
	if trimmed[0] != '{' {
		s.malformed = true
		return
	}

	var resp geminiResponse
	if json.Unmarshal(trimmed, &resp) != nil {
		s.malformed = true
		return
	}
	s.applyGeminiResponse(&resp, event == "error")
}

func (s *observerState) handleGeminiJSON(body []byte) {
	var resp geminiResponse
	if json.Unmarshal(body, &resp) != nil {
		s.verdict.raise(telemetry.Incomplete, reasonInvalidJSON)
		return
	}
	s.applyGeminiResponse(&resp, false)
}

func (s *observerState) applyGeminiResponse(resp *geminiResponse, isErrorEvent bool) {
	var u struct {
		Prompt     tokenCount `json:"promptTokenCount"`
		Candidates tokenCount `json:"candidatesTokenCount"`
		Total      tokenCount `json:"totalTokenCount"`
		Cached     tokenCount `json:"cachedContentTokenCount"`
	}
	if unmarshalObject(resp.UsageMetadata, &u) {
		s.usage.replace(u.Prompt, u.Candidates, u.Total, u.Cached)
	}
	if isErrorEvent {
		return
	}
	if hasErrorValue(resp.Error) {
		s.verdict.raise(telemetry.Failed, reasonUpstreamError)
		return
	}

	var pf struct {
		BlockReason jsonString `json:"blockReason"`
	}
	if unmarshalObject(resp.PromptFeedback, &pf) && pf.BlockReason != "" && pf.BlockReason != "BLOCK_REASON_UNSPECIFIED" {
		s.verdict.raise(telemetry.Incomplete, "prompt_blocked")
	}

	truncated, _ := walkJSONArray(resp.Candidates, maxArrayElems, func(pos int, elem json.RawMessage) bool {
		var cand struct {
			Index        tokenCount      `json:"index"`
			FinishReason jsonString      `json:"finishReason"`
			Content      json.RawMessage `json:"content"`
		}
		if !unmarshalObject(elem, &cand) {
			return false
		}
		if !s.hasContent && geminiContentHasData(cand.Content) {
			s.hasContent = true
		}

		idx, idxOK := pos, true
		switch cand.Index.state {
		case countValid:
			if cand.Index.val >= maxArrayElems {
				idxOK = false
			} else {
				idx = int(cand.Index.val)
			}
		case countInvalid:
			idxOK = false
		}

		var v verdict
		var hasFinish bool
		if cand.FinishReason != "FINISH_REASON_UNSPECIFIED" {
			v, hasFinish = mapReason(geminiFinishReasons, cand.FinishReason)
		}
		s.recordGeminiCandidate(idx, idxOK, v, hasFinish)
		return false
	})
	if truncated {
		s.geminiUnbounded = true
	}
}

func (s *observerState) recordGeminiCandidate(idx int, idxOK bool, v verdict, hasFinish bool) {
	if hasFinish && v.kind == telemetry.Failed {
		s.verdict.raise(v.kind, v.reason)
	}
	if !idxOK || idx < 0 || idx >= maxArrayElems {
		s.geminiUnbounded = true
		if hasFinish && v.kind != telemetry.Completed {
			s.verdict.raise(v.kind, v.reason)
		}
		return
	}
	if idx >= len(s.geminiCands) {
		s.geminiCands = append(s.geminiCands, make([]geminiCandidateState, idx+1-len(s.geminiCands))...)
	}
	c := &s.geminiCands[idx]
	c.seen = true
	if hasFinish {
		c.verdict.raise(v.kind, v.reason)
	}
}

func geminiContentHasData(raw json.RawMessage) bool {
	var c struct {
		Parts json.RawMessage `json:"parts"`
	}
	if !unmarshalObject(raw, &c) {
		return false
	}
	budget := maxContentProbes
	return probeArray(c.Parts, &budget, func(elem json.RawMessage) bool {
		var p struct {
			Text           json.RawMessage `json:"text"`
			FunctionCall   json.RawMessage `json:"functionCall"`
			ExecutableCode json.RawMessage `json:"executableCode"`
			InlineData     json.RawMessage `json:"inlineData"`
			FileData       json.RawMessage `json:"fileData"`
		}
		return unmarshalObject(elem, &p) && (jsonNonEmptyString(p.Text) ||
			hasJSONValue(p.FunctionCall) ||
			hasJSONValue(p.ExecutableCode) ||
			hasJSONValue(p.InlineData) ||
			hasJSONValue(p.FileData))
	})
}
