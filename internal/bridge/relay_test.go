package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type testEncoder struct {
	*Stream
	finished, failed bool
}

func (e *testEncoder) Emit(ev turn.Event) error { return e.SSE("item", ev) }
func (e *testEncoder) Finish() error            { e.finished = true; return nil }
func (e *testEncoder) Fail(error) error         { e.failed = true; return nil }

func TestSharedHistory(t *testing.T) {
	var h History
	if h.Complete() || h.Result("missing", "", "") == nil || h.Call("id", "f", json.RawMessage("null")) == nil {
		t.Fatal("invalid history")
	}
	if h.Call("id", "f", json.RawMessage("{}")) != nil || h.Complete() || h.Result("id", "g", "") == nil {
		t.Fatal("unpaired call")
	}
	if h.Result("id", "f", "value") != nil || !h.Complete() || h.Result("id", "", "again") == nil || h.Call("id", "f", json.RawMessage("{}")) == nil {
		t.Fatal("duplicate result or call")
	}
	req := turn.Request{Input: h.Items}
	if _, err := declared(req); err == nil {
		t.Fatal("unknown tool")
	}
	for i := 0; i < 2; i++ {
		if AddTool(&req, "f", "", nil) != nil {
			t.Fatal("tool")
		}
		if _, err := declared(req); (err != nil) != (i == 1) {
			t.Fatal("tool uniqueness")
		}
	}
}

func TestRelayTerminalAndToolValidation(t *testing.T) {
	req := turn.Request{Input: []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"test"}`)}}
	if AddTool(&req, "f", "", nil) != nil {
		t.Fatal("tool")
	}
	text := turn.Event{Delta: "a"}
	call := turn.Event{Call: &turn.Call{ID: "id", Name: "f", Arguments: "{}"}}
	for _, tc := range []struct {
		name      string
		events    []turn.Event
		end, want error
		failed    bool
	}{
		{"text", []turn.Event{text, text}, nil, nil, false},
		{"tool", []turn.Event{text, call}, nil, nil, false},
		{"unknown", []turn.Event{{Call: &turn.Call{Name: "other", ID: "id", Arguments: "{}"}}}, nil, turn.ErrUnavailable, false},
		{"non-object", []turn.Event{{Call: &turn.Call{Name: "f", ID: "id", Arguments: "[]"}}}, nil, turn.ErrUnavailable, false},
		{"premature end", nil, nil, turn.ErrUnavailable, false},
		{"quota", []turn.Event{text}, turn.ErrQuota, turn.ErrQuota, true},
		{"trailing text", []turn.Event{call, text}, nil, turn.ErrUnavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			enc := &testEncoder{Stream: &Stream{Writer: w}}
			err := Relay(t.Context(), enc.Stream, enc, req, func(_ context.Context, _ string, _ turn.Request, emit turn.Emit) error {
				for _, e := range tc.events {
					if err := emit(e); err != nil {
						return err
					}
					if !w.Flushed {
						t.Fatal("delayed SSE")
					}
				}
				return tc.end
			})
			if !errors.Is(err, tc.want) || enc.finished != (tc.want == nil) || enc.failed != tc.failed {
				t.Fatalf("terminal: %v %+v", err, enc)
			}
		})
	}
}

func TestNativeStreamDeadline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		encode     func(*Stream, string, bool) Encoder
		want, stop string
	}{
		{"messages", NewAnthropic, "timeout_error", "message_stop"},
		{"gemini", NewGemini, "DEADLINE_EXCEEDED", "STOP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
				defer cancel()
				out := httptest.NewRecorder()
				stream := &Stream{Writer: out}
				req := turn.Request{Input: []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"hi"}`)}}
				err := Relay(ctx, stream, tc.encode(stream, "luna", true), req, func(ctx context.Context, _ string, _ turn.Request, emit turn.Emit) error {
					if err := emit(turn.Event{Delta: "visible"}); err != nil {
						return err
					}
					<-ctx.Done()
					return turn.ErrUnavailable
				})
				body := out.Body.String()
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(body, tc.want) || strings.Contains(body, tc.stop) {
					t.Fatalf("deadline missing: %v %s", err, body)
				}
			})
		})
	}
}

func TestNativeStreamErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		failure          error
		messages, gemini string
	}{
		{turn.ErrQuota, "rate_limit_error", "RESOURCE_EXHAUSTED"},
		{turn.ErrBusy, "rate_limit_error", "RESOURCE_EXHAUSTED"},
		{turn.ErrInvalid, "invalid_request_error", "INVALID_ARGUMENT"},
		{turn.ErrModel, "not_found_error", "NOT_FOUND"},
	} {
		for _, protocol := range []struct {
			encode func(*Stream, string, bool) Encoder
			want   string
		}{{NewAnthropic, tc.messages}, {NewGemini, tc.gemini}} {
			out := httptest.NewRecorder()
			stream := &Stream{Writer: out}
			req := turn.Request{Input: []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"hi"}`)}}
			err := Relay(t.Context(), stream, protocol.encode(stream, "luna", true), req, func(_ context.Context, _ string, _ turn.Request, emit turn.Emit) error {
				if err := emit(turn.Event{Delta: "visible"}); err != nil {
					return err
				}
				return tc.failure
			})
			body := out.Body.String()
			if !errors.Is(err, tc.failure) || !strings.Contains(body, protocol.want) || strings.Contains(body, tc.failure.Error()) || out.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("wrong native error: %v %s", err, body)
			}
		}
	}
}
