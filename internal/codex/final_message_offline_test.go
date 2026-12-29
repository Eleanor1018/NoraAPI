package codex

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// The real app-server synthesizes some item lifecycles and discards others.
// Exercise the whole handoff: a client tool request, its exact answer, and
// only then a controlled upstream event sequence with usage.
func TestOfflineLunaToolFinalMessage(t *testing.T) {
	for _, tc := range []struct {
		kind, want, empty string
		recovered         bool
	}{
		{"normal", "HELLO", "", false},
		{"no_delta", "HELLO", "", true},
		{"done_only", "HELLO", "", true},
		{"partial", "HE", "", false},
		{"empty", "", "empty_message", false},
		{"reasoning", "", "no_message", false},
		{"completed_only", "", "no_message", false},
		{"missing_done", "", "ambiguous", false},
		{"no_phase", "", "ambiguous", false},
		{"commentary", "", "ambiguous", false},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var n atomic.Int32
			first := responses.New(func(_ context.Context, _ string, _ turn.Request, emit turn.Emit) error {
				return emit(turn.Event{Call: &turn.Call{Namespace: "functions", Name: "nora_0", ID: "call_exec", Arguments: `{"input":"SAMPLE_EXEC"}`}})
			})
			runner := offlineLunaRunner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch n.Add(1) {
				case 1:
					first.ServeHTTP(w, r)
				case 2:
					writeLunaSSE(w, finalMessageEvents(tc.kind))
				default:
					t.Error("unexpected upstream replay")
					w.WriteHeader(400)
				}
			}))
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			q := turn.Request{Model: "gpt-5.6-luna", Scope: strings.Repeat("a", 64), Input: []json.RawMessage{
				json.RawMessage(`{"type":"additional_tools","tools":[` + lunaNamespace + `]}`), turn.TextMessage("user", "offline tool")}}
			var calls int
			var text strings.Builder
			var usage *telemetry.Usage
			emit := func(e turn.Event) error {
				if e.Call != nil {
					calls++
				}
				if e.Usage != nil {
					usage = e.Usage
				}
				text.WriteString(e.Delta)
				return nil
			}
			if err := runner.Run(ctx, q, emit); err != nil || n.Load() != 1 || calls != 1 || text.Len() != 0 {
				t.Fatalf("tool handoff: err=%v requests=%d calls=%d", err, n.Load(), calls)
			}
			q.Input = append(q.Input,
				json.RawMessage(`{"type":"custom_tool_call","namespace":"functions","name":"exec","call_id":"call_exec","input":"SAMPLE_EXEC"}`),
				json.RawMessage(`{"type":"custom_tool_call_output","call_id":"call_exec","output":"OFFLINE_RESULT"}`))
			var path telemetry.RunnerPath
			err := runner.Run(turn.WithPath(ctx, &path), q, emit)
			if err != nil || n.Load() != 2 || calls != 1 || path.Mode != "tool" ||
				path.EmptyCause != tc.empty || path.FinalOnly != tc.recovered || text.String() != tc.want {
				t.Fatalf("err=%v requests=%d calls=%d path=%+v text=%q", err, n.Load(), calls, path, text.String())
			}
			if usage == nil || usage.Total == nil || *usage.Total != 62 {
				t.Fatalf("missing usage: %+v", usage)
			}
		})
	}
}

func finalMessageEvents(kind string) []object {
	text := "HELLO"
	if kind == "empty" {
		text = ""
	}
	start := object{"id": "msg_x", "type": "message", "role": "assistant", "phase": "final_answer", "status": "in_progress", "content": []object{}}
	done := object{"id": "msg_x", "type": "message", "role": "assistant", "phase": "final_answer", "status": "completed", "content": []object{{"type": "output_text", "text": text}}}
	switch kind {
	case "no_phase":
		delete(start, "phase")
		delete(done, "phase")
	case "commentary":
		start["phase"], done["phase"] = "commentary", "commentary"
	case "reasoning":
		start = object{"type": "reasoning", "id": "rs_x", "summary": []object{}}
		done = start
	}
	events := []object{{"type": "response.created", "response": object{"id": "resp_x", "status": "in_progress"}}}
	if kind != "done_only" && kind != "completed_only" {
		events = append(events, object{"type": "response.output_item.added", "item": start, "output_index": 0})
	}
	if kind == "partial" || kind == "normal" {
		if kind == "partial" {
			text = "HE"
		}
		events = append(events, object{"type": "response.output_text.delta", "item_id": "msg_x", "delta": text, "content_index": 0, "output_index": 0})
	}
	if kind != "completed_only" && kind != "missing_done" {
		events = append(events, object{"type": "response.output_item.done", "item": done, "output_index": 0})
	}
	return append(events, object{"type": "response.completed", "response": object{
		"id": "resp_x", "status": "completed", "output": []object{done},
		"usage": object{"input_tokens": 50, "output_tokens": 12, "total_tokens": 62},
	}})
}
