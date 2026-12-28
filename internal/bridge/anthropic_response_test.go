package bridge

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/observe"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestAnthropicResponse(t *testing.T) {
	call := &turn.Call{ID: "call_1", Name: "Read", Arguments: `{"path":"a","n":9007199254740993}`}
	input, cached, first, output := int64(20), int64(3), int64(2), int64(7)
	for _, stream := range []bool{false, true} {
		w := httptest.NewRecorder()
		enc := NewAnthropic(&Stream{Writer: w}, "luna", stream)
		for _, ev := range []turn.Event{
			{KeepAlive: true}, {Delta: "你"}, {Delta: "好\n"},
			{Usage: &telemetry.Usage{Input: &input, Output: &first, Cached: &cached}},
			{Usage: &telemetry.Usage{Output: &output}}, {Call: call},
		} {
			if err := enc.Emit(ev); err != nil {
				t.Fatal(err)
			}
			if stream && ev.Delta == "你" && (!w.Flushed || !strings.Contains(w.Body.String(), "你")) {
				t.Fatal("missing first delta before completion")
			}
		}
		if (!stream && w.Body.Len() != 0) || strings.Contains(w.Body.String(), "call_1") {
			t.Fatal("released a pending tool before completion")
		}
		if err := enc.Finish(); err != nil {
			t.Fatal(err)
		}
		o := observe.New("anthropic")
		if stream {
			o.Feed(w.Body.Bytes())
			frames := anthropicFrames(t, w.Body.String(),
				"message_start ping content_block_start content_block_delta content_block_delta content_block_stop "+
					"content_block_start content_block_delta content_block_stop message_delta message_stop")
			start, tool, args := frames[0]["message"].(map[string]any), frames[6]["content_block"].(map[string]any), frames[7]["delta"].(map[string]any)
			if start["stop_reason"] != nil || start["model"] != "luna" || len(start["content"].([]any)) != 0 ||
				tool["type"] != "tool_use" || tool["id"] != call.ID || tool["name"] != call.Name || len(tool["input"].(map[string]any)) != 0 ||
				args["type"] != "input_json_delta" || args["partial_json"] != call.Arguments {
				t.Fatalf("bad message frames: %s", w.Body)
			}
			for i, index := range []float64{0, 0, 0, 0, 1, 1, 1} {
				if frames[i+2]["index"] != index {
					t.Fatalf("bad block index: %v", frames[i+2])
				}
			}
		} else {
			o.JSON(w.Body.Bytes())
			var msg struct {
				ID, Type, Role, Model string
				Content               []anthropicBlock
			}
			if json.Unmarshal(w.Body.Bytes(), &msg) != nil || !strings.HasPrefix(msg.ID, "msg_") ||
				msg.Type != "message" || msg.Role != "assistant" || msg.Model != "luna" || len(msg.Content) != 2 ||
				msg.Content[0].Text == nil || *msg.Content[0].Text != "你好\n" || msg.Content[1].ID != call.ID ||
				msg.Content[1].Name != call.Name || string(msg.Content[1].Input) != call.Arguments {
				t.Fatalf("bad message: %s", w.Body)
			}
		}
		got := o.Result()
		u := got.Usage
		if !o.HasContent() || got.Outcome != telemetry.Completed || got.Reason != "tool_use" ||
			u.Input == nil || *u.Input != input || u.Cached == nil || *u.Cached != cached || u.Output == nil || *u.Output != output {
			t.Fatalf("usage or outcome lost: %+v, %s", got, w.Body)
		}
	}
}

func anthropicFrames(t *testing.T, text, want string) []map[string]any {
	t.Helper()
	frames := strings.Split(strings.TrimSuffix(text, "\n\n"), "\n\n")
	events := strings.Fields(want)
	if len(frames) != len(events) {
		t.Fatalf("want %s, got %s", want, text)
	}
	data := make([]map[string]any, len(frames))
	for i, frame := range frames {
		raw, ok := strings.CutPrefix(frame, "event: "+events[i]+"\ndata: ")
		if !ok || json.Unmarshal([]byte(raw), &data[i]) != nil || data[i]["type"] != events[i] {
			t.Fatalf("invalid %s: %q", events[i], frame)
		}
	}
	return data
}

func TestAnthropicFinalFrames(t *testing.T) {
	for _, fail := range []bool{false, true} {
		w := httptest.NewRecorder()
		enc := NewAnthropic(&Stream{Writer: w}, "luna", true)
		if err := enc.Emit(turn.Event{Delta: "text"}); err != nil {
			t.Fatal(err)
		}
		const prefix = "message_start content_block_start content_block_delta "
		if fail {
			if err := enc.Fail(errors.New("private")); err != nil {
				t.Fatal(err)
			}
			anthropicFrames(t, w.Body.String(), prefix+"error")
			if strings.Contains(w.Body.String(), "private") {
				t.Fatal("leaked raw error")
			}
		} else {
			if err := enc.Finish(); err != nil {
				t.Fatal(err)
			}
			frames := anthropicFrames(t, w.Body.String(), prefix+"content_block_stop message_delta message_stop")
			if frames[4]["delta"].(map[string]any)["stop_reason"] != "end_turn" {
				t.Fatalf("bad terminal reason: %s", w.Body)
			}
		}
	}
}
