// Package responses implements the OpenAI Responses HTTP protocol adapter
// backed by a turn.Execute function.
package responses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const (
	MaxBodyBytes    = 8 << 20 // 8 MiB
	maxSessionBytes = 128
	maxModelBytes   = 256
)

// ErrNoOutput means a dispatched generation finished with no deliverable
// message or tool. A retry could repeat work the client already performed.
var ErrNoOutput = errors.New("missing generated output")

var errMalformedCall = errors.New("malformed tool call from worker")

// New returns an http.Handler serving POST /v1/responses requests.
func New(execute turn.Execute) http.Handler {
	return &handler{
		execute:      execute,
		maxBodyBytes: MaxBodyBytes,
		now:          time.Now,
	}
}

type handler struct {
	execute      turn.Execute
	maxBodyBytes int64
	now          func() time.Time
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, httpError{
			status:  http.StatusMethodNotAllowed,
			errType: "invalid_request_error",
			code:    "method_not_allowed",
			message: "method not allowed",
		})
		return
	}

	req, errResp := h.decodeRequest(w, r)
	if errResp != nil {
		writeError(w, *errResp)
		return
	}

	if h.execute == nil {
		writeError(w, classifyError(turn.ErrUnavailable))
		return
	}

	session := SessionHint(r.Header)
	if req.stream {
		h.serveSSE(w, r, session, req.turn)
		return
	}
	h.serveJSON(w, r, session, req.turn)
}

func (h *handler) serveJSON(w http.ResponseWriter, r *http.Request, session string, turnReq turn.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var (
		output      = make([]any, 0, 2)
		openMsgID   string
		openMsgText strings.Builder
		emitErr     error
	)

	flushOpenMessage := func() {
		if openMsgID == "" {
			return
		}
		output = append(output, completedMessageItem(openMsgID, openMsgText.String()))
		openMsgID = ""
		openMsgText.Reset()
	}

	emit := func(ev turn.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if emitErr != nil {
			return emitErr
		}
		if ev.Delta == "" && ev.Call == nil {
			return nil
		}
		if ev.Call != nil && (ev.Call.ID == "" || ev.Call.Name == "") {
			emitErr = errMalformedCall
			return emitErr
		}
		if ev.Delta != "" {
			if openMsgID == "" {
				openMsgID = newID("msg")
			}
			openMsgText.WriteString(ev.Delta)
		}
		if ev.Call != nil {
			flushOpenMessage()
			output = append(output, completedFunctionCallItem(newID("fc"), *ev.Call))
		}
		return nil
	}

	err := h.execute(ctx, session, turnReq, emit)
	if err == nil {
		err = emitErr
	}
	if err != nil {
		if errors.Is(r.Context().Err(), context.Canceled) {
			return
		}
		if errors.Is(err, ErrNoOutput) {
			w.Header().Set("X-Should-Retry", "false")
		}
		writeError(w, classifyError(err))
		return
	}
	if ctxErr := r.Context().Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.Canceled) {
			return
		}
		writeError(w, classifyError(ctxErr))
		return
	}

	flushOpenMessage()
	resp := responseObject{
		ID:        newID("resp"),
		Object:    "response",
		CreatedAt: h.now().Unix(),
		Status:    "completed",
		Model:     turnReq.Model,
		Output:    output,
	}
	writeJSON(w, http.StatusOK, resp)
}

type parsedRequest struct {
	turn   turn.Request
	stream bool
}

type wireRequest struct {
	Model              string          `json:"model"`
	Instructions       string          `json:"instructions"`
	Input              json.RawMessage `json:"input"`
	Tools              json.RawMessage `json:"tools"`
	ToolChoice         json.RawMessage `json:"tool_choice"`
	Reasoning          json.RawMessage `json:"reasoning"`
	Text               json.RawMessage `json:"text"`
	Stream             *bool           `json:"stream"`
	PreviousResponseID *string         `json:"previous_response_id"`
	Conversation       json.RawMessage `json:"conversation"`
	Background         *bool           `json:"background"`
	Prompt             json.RawMessage `json:"prompt"`
}

func (h *handler) decodeRequest(w http.ResponseWriter, r *http.Request) (parsedRequest, *httpError) {
	if r.Body == nil {
		e := badRequest("", "invalid_json", "request body is required")
		return parsedRequest{}, &e
	}

	body := http.MaxBytesReader(w, r.Body, h.maxBodyBytes)
	dec := json.NewDecoder(body)

	var wire *wireRequest
	if err := dec.Decode(&wire); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			e := errTooLarge()
			return parsedRequest{}, &e
		}
		e := badRequest("", "invalid_json", "invalid JSON request body")
		return parsedRequest{}, &e
	}
	if wire == nil {
		e := badRequest("", "invalid_json", "request body must be a JSON object")
		return parsedRequest{}, &e
	}

	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			e := errTooLarge()
			return parsedRequest{}, &e
		}
		e := badRequest("", "invalid_json", "request body must contain a single JSON object")
		return parsedRequest{}, &e
	}

	if wire.PreviousResponseID != nil && strings.TrimSpace(*wire.PreviousResponseID) != "" {
		e := badRequest("previous_response_id", "unsupported_parameter", "previous_response_id is not supported; include full conversation history in input")
		return parsedRequest{}, &e
	}
	if hasStatefulConversation(wire.Conversation) {
		e := badRequest("conversation", "unsupported_parameter", "conversation is not supported; include full conversation history in input")
		return parsedRequest{}, &e
	}
	if wire.Background != nil && *wire.Background {
		e := badRequest("background", "unsupported_parameter", "background mode is not supported")
		return parsedRequest{}, &e
	}
	if isPresentJSON(wire.Prompt) {
		e := badRequest("prompt", "unsupported_parameter", "stored prompts are not supported")
		return parsedRequest{}, &e
	}

	model := strings.TrimSpace(wire.Model)
	if model == "" {
		e := badRequest("model", "missing_required_parameter", "model is required")
		return parsedRequest{}, &e
	}
	if len(model) > maxModelBytes {
		e := badRequest("model", "invalid_value", "model is too long")
		return parsedRequest{}, &e
	}

	input, errResp := parseInput(wire.Input)
	if errResp != nil {
		return parsedRequest{}, errResp
	}

	tools, errResp := parseTools(wire.Tools)
	if errResp != nil {
		return parsedRequest{}, errResp
	}

	toolChoice, errResp := parseToolChoice(wire.ToolChoice)
	if errResp != nil {
		return parsedRequest{}, errResp
	}

	effort, errResp := parseEffort(wire.Reasoning)
	if errResp != nil {
		return parsedRequest{}, errResp
	}

	if errResp := validateText(wire.Text); errResp != nil {
		return parsedRequest{}, errResp
	}

	return parsedRequest{
		turn: turn.Request{
			Model:        model,
			Instructions: wire.Instructions,
			Input:        input,
			Tools:        tools,
			ToolChoice:   toolChoice,
			Effort:       effort,
		},
		stream: wire.Stream != nil && *wire.Stream,
	}, nil
}

func parseInput(raw json.RawMessage) ([]json.RawMessage, *httpError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		e := badRequest("input", "missing_required_parameter", "input is required")
		return nil, &e
	}

	switch trimmed[0] {
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			e := badRequest("input", "invalid_value", "invalid input string")
			return nil, &e
		}
		if text == "" {
			e := badRequest("input", "invalid_value", "input must not be empty")
			return nil, &e
		}
		return []json.RawMessage{turn.TextMessage("user", text)}, nil

	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			e := badRequest("input", "invalid_value", "invalid input array")
			return nil, &e
		}
		if len(items) == 0 {
			e := badRequest("input", "invalid_value", "input must not be empty")
			return nil, &e
		}
		for _, item := range items {
			tb := bytes.TrimSpace(item)
			if len(tb) == 0 || tb[0] != '{' {
				e := badRequest("input", "invalid_value", "each input item must be a JSON object")
				return nil, &e
			}
			var hdr struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(tb, &hdr); err != nil {
				e := badRequest("input", "invalid_value", "invalid input item")
				return nil, &e
			}
			switch hdr.Type {
			case "item_reference":
				e := badRequest("input", "unsupported_value", "item_reference is not supported; include full conversation history in input")
				return nil, &e
			case "function_call_output":
				var out struct {
					CallID string `json:"call_id"`
				}
				if err := json.Unmarshal(tb, &out); err != nil || strings.TrimSpace(out.CallID) == "" {
					e := badRequest("input", "invalid_value", "function_call_output requires a non-empty call_id")
					return nil, &e
				}
			}
		}
		return items, nil

	default:
		e := badRequest("input", "invalid_value", "input must be a string or an array of items")
		return nil, &e
	}
}

func parseTools(raw json.RawMessage) ([]json.RawMessage, *httpError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] != '[' {
		e := badRequest("tools", "invalid_value", "tools must be a JSON array")
		return nil, &e
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		e := badRequest("tools", "invalid_value", "invalid tools array")
		return nil, &e
	}
	for _, item := range items {
		tb := bytes.TrimSpace(item)
		if len(tb) == 0 || tb[0] != '{' {
			e := badRequest("tools", "invalid_value", "each tool must be a JSON object")
			return nil, &e
		}
	}
	if len(items) == 0 {
		return nil, nil
	}
	return items, nil
}

func parseToolChoice(raw json.RawMessage) (string, *httpError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	var choice string
	if err := json.Unmarshal(trimmed, &choice); err == nil {
		switch choice {
		case "", "auto", "none":
			return choice, nil
		case "required":
			e := badRequest("tool_choice", "unsupported_value", `tool_choice "required" is not supported`)
			return "", &e
		default:
			e := badRequest("tool_choice", "unsupported_value", `tool_choice must be "auto" or "none"`)
			return "", &e
		}
	}
	if trimmed[0] == '{' {
		e := badRequest("tool_choice", "unsupported_value", `specific or forced tool_choice objects are not supported; use "auto" or "none"`)
		return "", &e
	}
	e := badRequest("tool_choice", "invalid_value", `tool_choice must be "auto" or "none"`)
	return "", &e
}

func parseEffort(raw json.RawMessage) (string, *httpError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] != '{' {
		e := badRequest("reasoning", "invalid_value", "reasoning must be a JSON object")
		return "", &e
	}
	var cfg struct {
		Effort *string `json:"effort"`
	}
	if err := json.Unmarshal(trimmed, &cfg); err != nil {
		e := badRequest("reasoning", "invalid_value", "invalid reasoning configuration")
		return "", &e
	}
	if cfg.Effort == nil {
		return "", nil
	}
	effort := strings.TrimSpace(*cfg.Effort)
	if len(effort) > 64 {
		e := badRequest("reasoning.effort", "invalid_value", "reasoning effort is too long")
		return "", &e
	}
	return effort, nil
}

func validateText(raw json.RawMessage) *httpError {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] != '{' {
		e := badRequest("text", "invalid_value", "text must be a JSON object")
		return &e
	}
	var cfg struct {
		Format json.RawMessage `json:"format"`
	}
	if err := json.Unmarshal(trimmed, &cfg); err != nil {
		e := badRequest("text", "invalid_value", "invalid text configuration")
		return &e
	}
	fmtRaw := bytes.TrimSpace(cfg.Format)
	if len(fmtRaw) == 0 || bytes.Equal(fmtRaw, []byte("null")) {
		return nil
	}
	if fmtRaw[0] != '{' {
		e := badRequest("text.format", "invalid_value", "text.format must be a JSON object")
		return &e
	}
	var fmtCfg struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(fmtRaw, &fmtCfg); err != nil {
		e := badRequest("text.format", "invalid_value", "invalid text.format configuration")
		return &e
	}
	if fmtCfg.Type != "" && fmtCfg.Type != "text" {
		e := badRequest("text.format", "unsupported_value", "only text output format is supported")
		return &e
	}
	return nil
}

func hasStatefulConversation(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return strings.TrimSpace(s) != ""
	}
	return true
}

func isPresentJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func SessionHint(h http.Header) string {
	return sessionHint(h, false)
}

// ReuseHint never trusts a truncated or duplicated identifier for continuation.
func ReuseHint(h http.Header) string {
	return sessionHint(h, true)
}

func sessionHint(h http.Header, strict bool) string {
	for _, key := range []string{"Thread-Id", "Thread_id", "Session-Id", "Session_id", "X-Claude-Code-Session-Id", "X-Session-Id"} {
		values := h.Values(key)
		if len(values) == 0 {
			continue
		}
		if strict {
			if len(values) != 1 || len(values[0]) > maxSessionBytes || strings.Contains(values[0], ",") {
				return ""
			}
			// Codex sends both thread and session IDs. Preserve thread priority,
			// but do not let a second spelling override the same identifier.
			if key == "Thread-Id" || key == "Session-Id" {
				if len(h.Values(strings.Replace(key, "-", "_", 1))) != 0 {
					return ""
				}
			}
		}
		if s := sanitizeSession(values[0]); s != "" {
			return s
		}
		if strict {
			return ""
		}
	}
	return ""
}

func sanitizeSession(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !utf8.ValidString(s) {
		return ""
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	if len(s) <= maxSessionBytes {
		return s
	}
	n := 0
	for i := range s {
		if i > maxSessionBytes {
			break
		}
		n = i
	}
	return s[:n]
}

type httpError struct {
	status  int
	errType string
	param   string
	code    string
	message string
}

type apiErrorEnvelope struct {
	Error apiErrorBody `json:"error"`
}

type apiErrorBody struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    string  `json:"code"`
}

func badRequest(param, code, message string) httpError {
	return httpError{
		status:  http.StatusBadRequest,
		errType: "invalid_request_error",
		param:   param,
		code:    code,
		message: message,
	}
}

func errTooLarge() httpError {
	return httpError{
		status:  http.StatusRequestEntityTooLarge,
		errType: "invalid_request_error",
		code:    "request_too_large",
		message: "request body too large",
	}
}

func serverError() httpError {
	return httpError{
		status:  http.StatusInternalServerError,
		errType: "server_error",
		code:    "server_error",
		message: "internal server error",
	}
}

// classifyError maps internal/turn errors to sanitized OpenAI API errors.
// It never forwards raw error strings to clients.
func classifyError(err error) httpError {
	switch {
	case errors.Is(err, ErrNoOutput):
		return httpError{
			status:  http.StatusBadGateway,
			errType: "server_error",
			code:    "no_output",
			message: "generation ended without text or a tool call",
		}
	case errors.Is(err, turn.ErrInvalid):
		return httpError{
			status:  http.StatusBadRequest,
			errType: "invalid_request_error",
			code:    "invalid_request",
			message: "unsupported or malformed input",
		}
	case errors.Is(err, turn.ErrModel):
		return httpError{
			status:  http.StatusNotFound,
			errType: "invalid_request_error",
			param:   "model",
			code:    "model_not_found",
			message: "model not available",
		}
	case errors.Is(err, turn.ErrBusy):
		return httpError{
			status:  http.StatusTooManyRequests,
			errType: "rate_limit_error",
			code:    "rate_limit_exceeded",
			message: "worker capacity exceeded",
		}
	case errors.Is(err, turn.ErrUnavailable):
		return httpError{
			status:  http.StatusServiceUnavailable,
			errType: "server_error",
			code:    "service_unavailable",
			message: "no available worker",
		}
	case errors.Is(err, context.DeadlineExceeded):
		return httpError{
			status:  http.StatusGatewayTimeout,
			errType: "server_error",
			code:    "timeout",
			message: "request timed out",
		}
	default:
		return serverError()
	}
}

func writeError(w http.ResponseWriter, e httpError) {
	var param *string
	if e.param != "" {
		p := e.param
		param = &p
	}
	writeJSON(w, e.status, apiErrorEnvelope{
		Error: apiErrorBody{
			Message: e.message,
			Type:    e.errType,
			Param:   param,
			Code:    e.code,
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	payload, err := marshalJSON(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"internal server error","type":"server_error","param":null,"code":"server_error"}}` + "\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(payload, '\n'))
}

// WriteError translates pre-stream routing failures to a sanitized API error.
func WriteError(w http.ResponseWriter, err error) {
	writeError(w, classifyError(err))
}

// StatusCode maps execution errors to their public HTTP status.
func StatusCode(err error) int { return classifyError(err).status }
