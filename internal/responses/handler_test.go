package responses_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type sseFrame struct {
	Event string
	Data  map[string]any
	Raw   string
}

func parseSSE(t *testing.T, body string) []sseFrame {
	t.Helper()
	var frames []sseFrame
	scanner := bufio.NewScanner(strings.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var eventName string
	var dataLines []string

	flush := func() {
		if eventName == "" && len(dataLines) == 0 {
			return
		}
		raw := strings.Join(dataLines, "\n")
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("invalid JSON in SSE frame %q: %v\nraw=%s", eventName, err, raw)
		}
		frames = append(frames, sseFrame{
			Event: eventName,
			Data:  parsed,
			Raw:   raw,
		})
		eventName = ""
		dataLines = nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "event: "):
			eventName = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			dataLines = append(dataLines, strings.TrimPrefix(line, "data: "))
		default:
			t.Fatalf("unexpected SSE line: %q", line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan SSE: %v", err)
	}
	flush()
	return frames
}

func assertSequenceAndTypes(t *testing.T, frames []sseFrame, wantEvents []string) {
	t.Helper()
	if len(frames) != len(wantEvents) {
		got := make([]string, len(frames))
		for i, f := range frames {
			got[i] = f.Event
		}
		t.Fatalf("SSE event count mismatch:\ngot  (%d): %v\nwant (%d): %v", len(got), got, len(wantEvents), wantEvents)
	}
	for i, want := range wantEvents {
		f := frames[i]
		if f.Event != want {
			t.Fatalf("frame[%d]: event = %q, want %q", i, f.Event, want)
		}
		if gotType, _ := f.Data["type"].(string); gotType != want {
			t.Fatalf("frame[%d]: data.type = %q, want %q", i, gotType, want)
		}
		seq, ok := f.Data["sequence_number"].(float64)
		if !ok || int(seq) != i {
			t.Fatalf("frame[%d]: sequence_number = %v, want %d", i, f.Data["sequence_number"], i)
		}
	}
}

func postJSON(t *testing.T, h http.Handler, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestNonStreamTextAndStringInputNormalization(t *testing.T) {
	var gotReq turn.Request
	var gotSession string

	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		gotSession = session
		gotReq = req
		if err := emit(turn.Event{Delta: "Hello, "}); err != nil {
			return err
		}
		return emit(turn.Event{Delta: "world!"})
	})

	rec := postJSON(t, h, `{
		"model": "gpt-5.4",
		"instructions": "Be concise.",
		"input": "Remember codename Egret",
		"tool_choice": "auto",
		"reasoning": {"effort": "high"},
		"stream": false
	}`, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	if gotSession != "" {
		t.Fatalf("session = %q, want empty", gotSession)
	}
	if gotReq.Model != "gpt-5.4" || gotReq.Instructions != "Be concise." || gotReq.ToolChoice != "auto" || gotReq.Effort != "high" {
		t.Fatalf("unexpected turn.Request: %+v", gotReq)
	}
	if len(gotReq.Input) != 1 {
		t.Fatalf("len(Input) = %d, want 1", len(gotReq.Input))
	}
	var norm struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(gotReq.Input[0], &norm); err != nil {
		t.Fatalf("unmarshal normalized input: %v", err)
	}
	if norm.Type != "message" || norm.Role != "user" || len(norm.Content) != 1 || norm.Content[0].Type != "input_text" || norm.Content[0].Text != "Remember codename Egret" {
		t.Fatalf("unexpected normalized input: %+v", norm)
	}

	if strings.Contains(rec.Body.String(), `"usage"`) {
		t.Fatalf("response must not include fake usage: %s", rec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if id, _ := resp["id"].(string); !strings.HasPrefix(id, "resp_") {
		t.Fatalf("id = %q, want resp_ prefix", id)
	}
	if resp["object"] != "response" || resp["status"] != "completed" || resp["model"] != "gpt-5.4" {
		t.Fatalf("unexpected response header fields: %+v", resp)
	}
	if resp["error"] != nil {
		t.Fatalf("error = %v, want nil", resp["error"])
	}
	output, ok := resp["output"].([]any)
	if !ok || len(output) != 1 {
		t.Fatalf("output = %#v, want 1 item", resp["output"])
	}
	msg := output[0].(map[string]any)
	if msg["type"] != "message" || msg["role"] != "assistant" || msg["status"] != "completed" {
		t.Fatalf("unexpected message item: %#v", msg)
	}
	content := msg["content"].([]any)
	part := content[0].(map[string]any)
	if part["type"] != "output_text" || part["text"] != "Hello, world!" {
		t.Fatalf("unexpected content part: %#v", part)
	}
	if ann, ok := part["annotations"].([]any); !ok || len(ann) != 0 {
		t.Fatalf("annotations = %#v, want empty array", part["annotations"])
	}
}

func TestNonStreamFunctionCallAndCombinedOutput(t *testing.T) {
	t.Run("function_call_only", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			return emit(turn.Event{
				Call: &turn.Call{
					ID:        "call_exact_99",
					Name:      "read_file",
					Arguments: `{"path":"README.md","lines":[1,20]}`,
				},
			})
		})

		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"read README"}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		output := resp["output"].([]any)
		if len(output) != 1 {
			t.Fatalf("len(output) = %d, want 1", len(output))
		}
		fc := output[0].(map[string]any)
		if id, _ := fc["id"].(string); !strings.HasPrefix(id, "fc_") {
			t.Fatalf("fc id = %q, want fc_ prefix", id)
		}
		if fc["type"] != "function_call" || fc["status"] != "completed" {
			t.Fatalf("unexpected function_call item: %#v", fc)
		}
		if fc["call_id"] != "call_exact_99" || fc["name"] != "read_file" || fc["arguments"] != `{"path":"README.md","lines":[1,20]}` {
			t.Fatalf("function_call mismatch: %#v", fc)
		}
	})

	t.Run("text_and_function_call", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			if err := emit(turn.Event{Delta: "Checking file..."}); err != nil {
				return err
			}
			return emit(turn.Event{
				Call: &turn.Call{
					ID:        "call_combo_1",
					Name:      "shell",
					Arguments: `{"cmd":"ls -la"}`,
				},
			})
		})

		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"list files"}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		output := resp["output"].([]any)
		if len(output) != 2 {
			t.Fatalf("len(output) = %d, want 2", len(output))
		}
		if output[0].(map[string]any)["type"] != "message" {
			t.Fatalf("output[0] = %#v, want message", output[0])
		}
		fc := output[1].(map[string]any)
		if fc["type"] != "function_call" || fc["call_id"] != "call_combo_1" || fc["arguments"] != `{"cmd":"ls -la"}` {
			t.Fatalf("output[1] = %#v", fc)
		}
	})

	t.Run("empty_turn", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			return nil
		})
		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi"}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		output, ok := resp["output"].([]any)
		if !ok || len(output) != 0 {
			t.Fatalf("output = %#v, want empty slice", resp["output"])
		}
	})
}

type flushSpy struct {
	*httptest.ResponseRecorder
	flushes int
}

func (f *flushSpy) Flush() {
	f.flushes++
	f.ResponseRecorder.Flush()
}

func TestStreamSSETextSequenceAndIncrementalFlush(t *testing.T) {
	var flushesAfterFirstDelta int
	spy := &flushSpy{ResponseRecorder: httptest.NewRecorder()}

	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		if err := emit(turn.Event{Delta: "Hello"}); err != nil {
			return err
		}
		flushesAfterFirstDelta = spy.flushes
		if err := emit(turn.Event{}); err != nil { // no-op event should be ignored
			return err
		}
		return emit(turn.Event{Delta: " <world> & friends\nline2"})
	})

	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","input":"greet","stream":true}`))
	h.ServeHTTP(spy, req)

	if spy.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", spy.Code, spy.Body.String())
	}
	if ct := spy.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	if flushesAfterFirstDelta == 0 {
		t.Fatalf("expected incremental flush immediately after first delta, got 0 flushes")
	}

	rawBody := spy.Body.String()
	if strings.Contains(rawBody, `"usage"`) {
		t.Fatalf("stream must not contain fake usage: %s", rawBody)
	}
	if strings.Contains(rawBody, "[DONE]") {
		t.Fatalf("Responses SSE must not emit [DONE]: %s", rawBody)
	}

	frames := parseSSE(t, rawBody)
	assertSequenceAndTypes(t, frames, []string{
		"response.created",
		"response.in_progress",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.delta",
		"response.output_text.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.completed",
	})

	respID := frames[0].Data["response"].(map[string]any)["id"].(string)
	itemID := frames[2].Data["item"].(map[string]any)["id"].(string)
	if !strings.HasPrefix(respID, "resp_") || !strings.HasPrefix(itemID, "msg_") {
		t.Fatalf("unexpected IDs: respID=%q itemID=%q", respID, itemID)
	}
	if frames[3].Data["item_id"] != itemID || frames[4].Data["item_id"] != itemID || frames[6].Data["item_id"] != itemID {
		t.Fatalf("item_id mismatch across text events")
	}
	if frames[4].Data["delta"] != "Hello" || frames[5].Data["delta"] != " <world> & friends\nline2" {
		t.Fatalf("unexpected deltas: %v, %v", frames[4].Data["delta"], frames[5].Data["delta"])
	}
	wantFull := "Hello <world> & friends\nline2"
	if frames[6].Data["text"] != wantFull {
		t.Fatalf("output_text.done text = %q, want %q", frames[6].Data["text"], wantFull)
	}
	completedResp := frames[9].Data["response"].(map[string]any)
	if completedResp["id"] != respID || completedResp["status"] != "completed" {
		t.Fatalf("unexpected completed response: %#v", completedResp)
	}
	out := completedResp["output"].([]any)
	if len(out) != 1 {
		t.Fatalf("len(output) = %d, want 1", len(out))
	}
}

func TestStreamSSEFunctionCallOnly(t *testing.T) {
	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		return emit(turn.Event{
			Call: &turn.Call{
				ID:        "call_local_42",
				Name:      "read_file",
				Arguments: `{"path":"README.md"}`,
			},
		})
	})

	rec := postJSON(t, h, `{"model":"gpt-5.4","input":"read README","stream":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	frames := parseSSE(t, rec.Body.String())
	assertSequenceAndTypes(t, frames, []string{
		"response.created",
		"response.in_progress",
		"response.output_item.added",
		"response.function_call_arguments.delta",
		"response.function_call_arguments.done",
		"response.output_item.done",
		"response.completed",
	})

	addedItem := frames[2].Data["item"].(map[string]any)
	itemID := addedItem["id"].(string)
	if addedItem["type"] != "function_call" || addedItem["status"] != "in_progress" || addedItem["call_id"] != "call_local_42" || addedItem["name"] != "read_file" || addedItem["arguments"] != "" {
		t.Fatalf("unexpected output_item.added item: %#v", addedItem)
	}
	if frames[3].Data["item_id"] != itemID || frames[3].Data["delta"] != `{"path":"README.md"}` {
		t.Fatalf("unexpected args delta: %#v", frames[3].Data)
	}
	if frames[4].Data["item_id"] != itemID || frames[4].Data["name"] != "read_file" || frames[4].Data["arguments"] != `{"path":"README.md"}` {
		t.Fatalf("unexpected args done: %#v", frames[4].Data)
	}
	doneItem := frames[5].Data["item"].(map[string]any)
	if doneItem["status"] != "completed" || doneItem["call_id"] != "call_local_42" || doneItem["arguments"] != `{"path":"README.md"}` {
		t.Fatalf("unexpected output_item.done item: %#v", doneItem)
	}
	completedOut := frames[6].Data["response"].(map[string]any)["output"].([]any)
	if len(completedOut) != 1 || completedOut[0].(map[string]any)["call_id"] != "call_local_42" {
		t.Fatalf("unexpected completed output: %#v", completedOut)
	}
}

func TestStreamSSETextFollowedByFunctionCall(t *testing.T) {
	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		if err := emit(turn.Event{Delta: "Let me read that."}); err != nil {
			return err
		}
		return emit(turn.Event{
			Call: &turn.Call{
				ID:        "call_after_text",
				Name:      "read_file",
				Arguments: `{"path":"go.mod"}`,
			},
		})
	})

	rec := postJSON(t, h, `{"model":"gpt-5.4","input":"inspect go.mod","stream":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	frames := parseSSE(t, rec.Body.String())
	assertSequenceAndTypes(t, frames, []string{
		"response.created",
		"response.in_progress",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.output_item.added",
		"response.function_call_arguments.delta",
		"response.function_call_arguments.done",
		"response.output_item.done",
		"response.completed",
	})

	if int(frames[2].Data["output_index"].(float64)) != 0 {
		t.Fatalf("message output_index = %v, want 0", frames[2].Data["output_index"])
	}
	if int(frames[8].Data["output_index"].(float64)) != 1 {
		t.Fatalf("function_call output_index = %v, want 1", frames[8].Data["output_index"])
	}
	out := frames[12].Data["response"].(map[string]any)["output"].([]any)
	if len(out) != 2 {
		t.Fatalf("len(output) = %d, want 2", len(out))
	}
	if out[0].(map[string]any)["type"] != "message" || out[1].(map[string]any)["type"] != "function_call" {
		t.Fatalf("unexpected output order: %#v", out)
	}
}

func TestStreamSSEEmptyArgsAndEmptyTurn(t *testing.T) {
	t.Run("empty_function_call_arguments", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			return emit(turn.Event{
				Call: &turn.Call{ID: "call_no_args", Name: "pwd", Arguments: ""},
			})
		})
		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"where am i","stream":true}`, nil)
		frames := parseSSE(t, rec.Body.String())
		assertSequenceAndTypes(t, frames, []string{
			"response.created",
			"response.in_progress",
			"response.output_item.added",
			"response.function_call_arguments.done",
			"response.output_item.done",
			"response.completed",
		})
		if frames[3].Data["arguments"] != "" {
			t.Fatalf("arguments = %q, want empty", frames[3].Data["arguments"])
		}
	})

	t.Run("empty_turn", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			return nil
		})
		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi","stream":true}`, nil)
		frames := parseSSE(t, rec.Body.String())
		assertSequenceAndTypes(t, frames, []string{
			"response.created",
			"response.in_progress",
			"response.completed",
		})
		out := frames[2].Data["response"].(map[string]any)["output"].([]any)
		if len(out) != 0 {
			t.Fatalf("len(output) = %d, want 0", len(out))
		}
	})
}

func TestArrayInputCodexExtensionsAndToolHistoryPassthrough(t *testing.T) {
	var gotReq turn.Request
	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		gotReq = req
		return emit(turn.Event{Delta: "Summary ready."})
	})

	body := `{
		"model": "gpt-5.4",
		"instructions": "Codex harness",
		"store": true,
		"include": ["reasoning.encrypted_content"],
		"parallel_tool_calls": false,
		"prompt_cache_key": "cache-key-ignored-for-session",
		"text": {"verbosity": "medium", "format": {"type": "text"}},
		"reasoning": {"effort": "xhigh", "summary": "auto"},
		"tool_choice": "none",
		"tools": [
			{"type":"function","name":"read_file","parameters":{"type":"object","properties":{"path":{"type":"string"}}}},
			{"type":"custom","name":"apply_patch","format":{"type":"grammar"}}
		],
		"input": [
			{"type":"message","role":"developer","content":[{"type":"input_text","text":"Follow repo rules"}]},
			{"type":"configuration_update","approval_policy":"on-request","sandbox_mode":"workspace-write"},
			{"type":"additional_tools","tools":[{"type":"function","name":"local_exec"}]},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"Read README"}]},
			{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"README.md\"}"},
			{"type":"function_call_output","call_id":"call_1","output":"# NoraAPI"}
		]
	}`

	rec := postJSON(t, h, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	if gotReq.ToolChoice != "none" || gotReq.Effort != "xhigh" {
		t.Fatalf("unexpected tool_choice/effort: %+v", gotReq)
	}
	if len(gotReq.Tools) != 2 {
		t.Fatalf("len(Tools) = %d, want 2", len(gotReq.Tools))
	}
	if len(gotReq.Input) != 6 {
		t.Fatalf("len(Input) = %d, want 6", len(gotReq.Input))
	}

	wantTypes := []string{"message", "configuration_update", "additional_tools", "message", "function_call", "function_call_output"}
	for i, wantType := range wantTypes {
		var hdr struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(gotReq.Input[i], &hdr); err != nil {
			t.Fatalf("unmarshal input[%d]: %v", i, err)
		}
		if hdr.Type != wantType {
			t.Fatalf("input[%d].type = %q, want %q", i, hdr.Type, wantType)
		}
	}
	if !strings.Contains(string(gotReq.Input[1]), `"approval_policy":"on-request"`) {
		t.Fatalf("configuration_update was not preserved raw: %s", string(gotReq.Input[1]))
	}
	if !strings.Contains(string(gotReq.Input[2]), `"local_exec"`) {
		t.Fatalf("additional_tools was not preserved raw: %s", string(gotReq.Input[2]))
	}
	if !strings.Contains(string(gotReq.Input[5]), `"output":"# NoraAPI"`) {
		t.Fatalf("function_call_output was not preserved raw: %s", string(gotReq.Input[5]))
	}
}

func TestSessionHintsAndLengthBounding(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		check   func(t *testing.T, got string)
	}{
		{
			name:    "none",
			headers: nil,
			check: func(t *testing.T, got string) {
				if got != "" {
					t.Fatalf("session = %q, want empty", got)
				}
			},
		},
		{
			name: "thread_id_beats_session_id",
			headers: map[string]string{
				"Thread-Id":  "thread-1",
				"Session-Id": "session-1",
			},
			check: func(t *testing.T, got string) {
				if got != "thread-1" {
					t.Fatalf("session = %q, want thread-1", got)
				}
			},
		},
		{
			name: "session_id_fallback",
			headers: map[string]string{
				"Session-Id": "  session-2  ",
			},
			check: func(t *testing.T, got string) {
				if got != "session-2" {
					t.Fatalf("session = %q, want session-2", got)
				}
			},
		},
		{
			name: "codex_underscore_session_id_fallback",
			headers: map[string]string{
				"session_id": "codex-sess-9",
			},
			check: func(t *testing.T, got string) {
				if got != "codex-sess-9" {
					t.Fatalf("session = %q, want codex-sess-9", got)
				}
			},
		},
		{
			name: "invalid_thread_id_falls_back_to_session_id",
			headers: map[string]string{
				"Thread-Id":  "bad\x00value",
				"Session-Id": "good-session",
			},
			check: func(t *testing.T, got string) {
				if got != "good-session" {
					t.Fatalf("session = %q, want good-session", got)
				}
			},
		},
		{
			name: "ascii_length_bounded",
			headers: map[string]string{
				"Thread-Id": strings.Repeat("x", 300),
			},
			check: func(t *testing.T, got string) {
				if len(got) != 128 {
					t.Fatalf("len(session) = %d, want 128", len(got))
				}
			},
		},
		{
			name: "utf8_length_bounded_cleanly",
			headers: map[string]string{
				"Session-Id": strings.Repeat("鹭", 100), // 3 bytes per rune
			},
			check: func(t *testing.T, got string) {
				if !utf8.ValidString(got) {
					t.Fatalf("truncated session is invalid UTF-8")
				}
				if len(got) == 0 || len(got) > 128 {
					t.Fatalf("len(session) = %d, want in (0, 128]", len(got))
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotSession string
			h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
				gotSession = session
				return emit(turn.Event{Delta: "ok"})
			})
			rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi","prompt_cache_key":"ignored"}`, tc.headers)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			tc.check(t, gotSession)
		})
	}
}

func TestRequestValidationAndRejections(t *testing.T) {
	called := false
	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		called = true
		return nil
	})

	t.Run("method_not_allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want 405", rec.Code)
		}
		if rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("Allow = %q, want POST", rec.Header().Get("Allow"))
		}
	})

	t.Run("body_too_large", func(t *testing.T) {
		oversized := `{"model":"gpt-5.4","input":"` + strings.Repeat("a", (8<<20)+1) + `"}`
		rec := postJSON(t, h, oversized, nil)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413; body=%s", rec.Code, rec.Body.String())
		}
	})

	cases := []struct {
		name      string
		body      string
		wantParam string
	}{
		{name: "empty_body", body: ``},
		{name: "null_body", body: `null`},
		{name: "invalid_json", body: `{not json`},
		{name: "trailing_json", body: `{"model":"gpt-5.4","input":"hi"}{"extra":1}`},
		{name: "missing_model", body: `{"input":"hi"}`, wantParam: "model"},
		{name: "missing_input", body: `{"model":"gpt-5.4"}`, wantParam: "input"},
		{name: "empty_input_string", body: `{"model":"gpt-5.4","input":""}`, wantParam: "input"},
		{name: "empty_input_array", body: `{"model":"gpt-5.4","input":[]}`, wantParam: "input"},
		{name: "invalid_input_type", body: `{"model":"gpt-5.4","input":123}`, wantParam: "input"},
		{name: "non_object_input_item", body: `{"model":"gpt-5.4","input":["bad"]}`, wantParam: "input"},
		{name: "function_call_output_without_call_id", body: `{"model":"gpt-5.4","input":[{"type":"function_call_output","output":"ok"}]}`, wantParam: "input"},
		{name: "previous_response_id", body: `{"model":"gpt-5.4","input":"hi","previous_response_id":"resp_123"}`, wantParam: "previous_response_id"},
		{name: "conversation_string", body: `{"model":"gpt-5.4","input":"hi","conversation":"conv_123"}`, wantParam: "conversation"},
		{name: "conversation_object", body: `{"model":"gpt-5.4","input":"hi","conversation":{"id":"conv_123"}}`, wantParam: "conversation"},
		{name: "item_reference_in_input", body: `{"model":"gpt-5.4","input":[{"type":"item_reference","id":"msg_123"}]}`, wantParam: "input"},
		{name: "background_true", body: `{"model":"gpt-5.4","input":"hi","background":true}`, wantParam: "background"},
		{name: "stored_prompt", body: `{"model":"gpt-5.4","input":"hi","prompt":{"id":"pmpt_1"}}`, wantParam: "prompt"},
		{name: "tool_choice_required", body: `{"model":"gpt-5.4","input":"hi","tool_choice":"required"}`, wantParam: "tool_choice"},
		{name: "tool_choice_function_object", body: `{"model":"gpt-5.4","input":"hi","tool_choice":{"type":"function","name":"read_file"}}`, wantParam: "tool_choice"},
		{name: "tool_choice_allowed_tools_object", body: `{"model":"gpt-5.4","input":"hi","tool_choice":{"type":"allowed_tools","mode":"required","tools":[]}}`, wantParam: "tool_choice"},
		{name: "tool_choice_unknown_string", body: `{"model":"gpt-5.4","input":"hi","tool_choice":"forced"}`, wantParam: "tool_choice"},
		{name: "text_format_json_schema", body: `{"model":"gpt-5.4","input":"hi","text":{"format":{"type":"json_schema","name":"x","schema":{}}}}`, wantParam: "text.format"},
		{name: "text_format_json_object", body: `{"model":"gpt-5.4","input":"hi","text":{"format":{"type":"json_object"}}}`, wantParam: "text.format"},
		{name: "tools_not_array", body: `{"model":"gpt-5.4","input":"hi","tools":{}}`, wantParam: "tools"},
		{name: "tool_not_object", body: `{"model":"gpt-5.4","input":"hi","tools":["bad"]}`, wantParam: "tools"},
		{name: "reasoning_not_object", body: `{"model":"gpt-5.4","input":"hi","reasoning":"high"}`, wantParam: "reasoning"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postJSON(t, h, tc.body, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			var env struct {
				Error struct {
					Message string  `json:"message"`
					Type    string  `json:"type"`
					Param   *string `json:"param"`
					Code    string  `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("unmarshal error body: %v", err)
			}
			if env.Error.Type != "invalid_request_error" || env.Error.Message == "" || env.Error.Code == "" {
				t.Fatalf("unexpected error envelope: %+v", env.Error)
			}
			if tc.wantParam != "" && (env.Error.Param == nil || *env.Error.Param != tc.wantParam) {
				t.Fatalf("error.param = %v, want %q", env.Error.Param, tc.wantParam)
			}
		})
	}

	if called {
		t.Fatalf("execute must not be called for invalid requests")
	}
}

func TestTurnErrorsWrappedAndSanitized(t *testing.T) {
	const secret = "TOP_SECRET_WORKER_CREDENTIAL_XYZ"

	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "invalid", err: turn.ErrInvalid, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "wrapped_invalid", err: fmt.Errorf("detail %s: %w", secret, turn.ErrInvalid), wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "model", err: turn.ErrModel, wantStatus: http.StatusNotFound, wantCode: "model_not_found"},
		{name: "wrapped_model", err: fmt.Errorf("detail %s: %w", secret, turn.ErrModel), wantStatus: http.StatusNotFound, wantCode: "model_not_found"},
		{name: "busy", err: turn.ErrBusy, wantStatus: http.StatusTooManyRequests, wantCode: "rate_limit_exceeded"},
		{name: "wrapped_busy", err: fmt.Errorf("detail %s: %w", secret, turn.ErrBusy), wantStatus: http.StatusTooManyRequests, wantCode: "rate_limit_exceeded"},
		{name: "unavailable", err: turn.ErrUnavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "service_unavailable"},
		{name: "wrapped_unavailable", err: fmt.Errorf("detail %s: %w", secret, turn.ErrUnavailable), wantStatus: http.StatusServiceUnavailable, wantCode: "service_unavailable"},
		{name: "timeout", err: fmt.Errorf("detail %s: %w", secret, context.DeadlineExceeded), wantStatus: http.StatusGatewayTimeout, wantCode: "timeout"},
		{name: "unknown_internal", err: errors.New("crash with " + secret), wantStatus: http.StatusInternalServerError, wantCode: "server_error"},
	}

	for _, stream := range []bool{false, true} {
		mode := "json"
		if stream {
			mode = "sse_before_first_event"
		}
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
					return tc.err
				})
				body := fmt.Sprintf(`{"model":"gpt-5.4","input":"hi","stream":%t}`, stream)
				rec := postJSON(t, h, body, nil)
				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), secret) {
					t.Fatalf("response leaked internal error detail: %s", rec.Body.String())
				}
				var env struct {
					Error struct {
						Message string `json:"message"`
						Code    string `json:"code"`
					} `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("unmarshal error: %v", err)
				}
				if env.Error.Code != tc.wantCode || env.Error.Message == "" {
					t.Fatalf("unexpected error body: %+v", env.Error)
				}
			})
		}
	}
}

func TestStreamMidStreamErrorEmitsSanitizedResponseFailed(t *testing.T) {
	const secret = "INTERNAL_POD_TOKEN_DO_NOT_LEAK"
	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		if err := emit(turn.Event{Delta: "partial"}); err != nil {
			return err
		}
		return fmt.Errorf("pod-0 died (%s): %w", secret, turn.ErrUnavailable)
	})

	rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi","stream":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("SSE leaked secret: %s", rec.Body.String())
	}

	frames := parseSSE(t, rec.Body.String())
	assertSequenceAndTypes(t, frames, []string{
		"response.created",
		"response.in_progress",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.failed",
	})

	failedResp := frames[5].Data["response"].(map[string]any)
	if failedResp["status"] != "failed" {
		t.Fatalf("status = %v, want failed", failedResp["status"])
	}
	errObj := failedResp["error"].(map[string]any)
	if errObj["code"] != "service_unavailable" || errObj["message"] != "no available worker" {
		t.Fatalf("unexpected response.failed error: %#v", errObj)
	}
}

func TestNilExecuteAndMalformedWorkerCall(t *testing.T) {
	t.Run("nil_execute", func(t *testing.T) {
		h := responses.New(nil)
		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi"}`, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})

	t.Run("malformed_call_non_stream", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			_ = emit(turn.Event{Call: &turn.Call{ID: "", Name: "read_file"}})
			return nil // even if worker swallows emit error
		})
		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi"}`, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("malformed_call_mid_stream", func(t *testing.T) {
		h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			if err := emit(turn.Event{Delta: "starting"}); err != nil {
				return err
			}
			_ = emit(turn.Event{Call: &turn.Call{ID: "call_1", Name: ""}})
			return nil
		})
		rec := postJSON(t, h, `{"model":"gpt-5.4","input":"hi","stream":true}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		frames := parseSSE(t, rec.Body.String())
		assertSequenceAndTypes(t, frames, []string{
			"response.created",
			"response.in_progress",
			"response.output_item.added",
			"response.content_part.added",
			"response.output_text.delta",
			"response.failed",
		})
	})
}

func TestDisconnectCancellationBeforeFirstEvent(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "json"
		if stream {
			name = "sse"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var observedCancel bool
			h := responses.New(func(execCtx context.Context, session string, req turn.Request, emit turn.Emit) error {
				cancel()
				<-execCtx.Done()
				observedCancel = true
				return execCtx.Err()
			})

			body := fmt.Sprintf(`{"model":"gpt-5.4","input":"hi","stream":%t}`, stream)
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)).WithContext(ctx)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if !observedCancel {
				t.Fatalf("expected execute context to be canceled")
			}
			if rec.Body.Len() != 0 {
				t.Fatalf("expected empty body after pre-response disconnect, got: %s", rec.Body.String())
			}
		})
	}
}

func TestDisconnectCancellationMidStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var secondEmitErr error
	var execObservedCancel bool

	h := responses.New(func(execCtx context.Context, session string, req turn.Request, emit turn.Emit) error {
		if err := emit(turn.Event{Delta: "chunk-1"}); err != nil {
			return err
		}
		cancel()
		<-execCtx.Done()
		execObservedCancel = true
		secondEmitErr = emit(turn.Event{Delta: "chunk-2-must-not-appear"})
		return execCtx.Err()
	})

	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","input":"stream","stream":true}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if !execObservedCancel {
		t.Fatalf("expected execute context to be canceled on client disconnect")
	}
	if !errors.Is(secondEmitErr, context.Canceled) {
		t.Fatalf("second emit err = %v, want context.Canceled", secondEmitErr)
	}
	body := rec.Body.String()
	if strings.Contains(body, "chunk-2-must-not-appear") {
		t.Fatalf("wrote delta after disconnect: %s", body)
	}
	if strings.Contains(body, "response.completed") || strings.Contains(body, "response.failed") {
		t.Fatalf("must not emit terminal event after client disconnect: %s", body)
	}
}

type failingWriter struct {
	header    http.Header
	failAfter int
	writes    int
	buf       bytes.Buffer
	status    int
	writeErr  error
}

func (f *failingWriter) Header() http.Header {
	if f.header == nil {
		f.header = make(http.Header)
	}
	return f.header
}

func (f *failingWriter) WriteHeader(statusCode int) {
	f.status = statusCode
}

func (f *failingWriter) Write(p []byte) (int, error) {
	f.writes++
	if f.writes > f.failAfter {
		return 0, f.writeErr
	}
	return f.buf.Write(p)
}

func TestWriteErrorCancelsExecuteContext(t *testing.T) {
	writeBoom := errors.New("broken pipe")
	var ctxCanceledOnWriteErr bool
	var emitErr error

	h := responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
		if err := emit(turn.Event{Delta: "first"}); err != nil {
			emitErr = err
			ctxCanceledOnWriteErr = errors.Is(ctx.Err(), context.Canceled)
			return err
		}
		return nil
	})

	// Fail on the 3rd SSE event write (after created & in_progress).
	fw := &failingWriter{failAfter: 2, writeErr: writeBoom}
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","input":"hi","stream":true}`))
	h.ServeHTTP(fw, req)

	if !errors.Is(emitErr, writeBoom) {
		t.Fatalf("emit err = %v, want %v", emitErr, writeBoom)
	}
	if !ctxCanceledOnWriteErr {
		t.Fatalf("expected execute ctx to be canceled after write error")
	}
}

func TestNoOutputHasOneFailedTerminal(t *testing.T) {
	for _, tc := range []struct {
		name              string
		stream, heartbeat bool
	}{
		{"json", false, false},
		{"stream", true, false},
		{"stream after heartbeat", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			h := responses.New(func(_ context.Context, _ string, _ turn.Request, emit turn.Emit) error {
				calls++
				if tc.heartbeat {
					if err := emit(turn.Event{KeepAlive: true}); err != nil {
						return err
					}
				}
				return fmt.Errorf("private diagnostic: %w", responses.ErrNoOutput)
			})
			rec := postJSON(t, h, fmt.Sprintf(`{"model":"m","input":"hi","stream":%t}`, tc.stream), nil)
			body := rec.Body.String()
			if calls != 1 || strings.Contains(body, "private") || strings.Count(body, `"code":"no_output"`) != 1 {
				t.Fatalf("calls=%d body=%q", calls, body)
			}
			if !tc.stream {
				if rec.Code != http.StatusBadGateway || rec.Header().Get("X-Should-Retry") != "false" {
					t.Fatal("missing explicit failure or retry hint")
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("unexpected status %d", rec.Code)
			}
			frames := parseSSE(t, strings.ReplaceAll(body, ": keepalive\n\n", ""))
			assertSequenceAndTypes(t, frames, []string{"response.created", "response.in_progress", "response.failed"})
			first := frames[0].Data["response"].(map[string]any)
			last := frames[2].Data["response"].(map[string]any)
			if first["id"] != last["id"] || last["status"] != "failed" || len(last["output"].([]any)) != 0 {
				t.Fatal("inconsistent failure", last)
			}
		})
	}
}
