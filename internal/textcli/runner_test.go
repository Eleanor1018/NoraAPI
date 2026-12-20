package textcli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestTextTranscript(t *testing.T) {
	q := turn.Request{Model: "m", Instructions: "Answer briefly.", Input: []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"@secrets /command"}`),
		json.RawMessage(`{"role":"assistant","content":[{"type":"output_text","text":"ok"}]}`),
	}}
	raw, err := buildTranscript(q, true)
	if err != nil || !json.Valid(raw) || strings.Contains(string(raw), "@") || !strings.Contains(string(raw), `\u0040secrets`) {
		t.Fatal("failed to isolate file mention")
	}
	for _, item := range []string{`{"type":"function_call"}`, `{"role":"user","content":[{"type":"input_image"}]}`, `{"role":"tool","content":"x"}`} {
		q.Input = []json.RawMessage{json.RawMessage(item)}
		if _, err = buildTranscript(q, false); !errors.Is(err, turn.ErrInvalid) {
			t.Error("allowed non-text content", item)
		}
	}
	q.Tools = []json.RawMessage{json.RawMessage(`{}`)}
	if _, err = buildTranscript(q, false); !errors.Is(err, turn.ErrInvalid) {
		t.Fatal("tools accepted")
	}
}

func TestBoundedStreams(t *testing.T) {
	const text = `{"type":"message","role":"assistant","delta":true,"content":"a"}` + "\n"
	const done = `{"type":"result","status":"success"}` + "\n"
	const event = `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"b"}}}` + "\n"
	const success = `{"type":"result","subtype":"success","is_error":false,"result":"b"}` + "\n"
	for _, v := range []struct {
		vendor, body, want string
		ok                 bool
	}{
		{"gemini", text + done, "a", true},
		{"gemini", text, "a", false},
		{"gemini", text + done + done, "a", false},
		{"gemini", `{"type":"tool_use"}` + "\n" + text + done, "", false},
		{"claude", `{"type":"system","event":"ui.render"}` + "\n" + event + success, "b", true},
		{"claude", event + `{"type":"result","is_error":true}`, "b", false},
		{"claude", event + `{"type":"result"}`, "b", false},
		{"claude", `{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use"}}}` + "\n" + event + success, "", false},
		{"claude", event + strings.Repeat("x", 5<<20), "b", false},
	} {
		var got string
		err := readEvents(strings.NewReader(v.body), v.vendor, func(e turn.Event) error { got += e.Delta; return nil })
		if (err == nil) != v.ok || v.want != got {
			t.Errorf("%s: %q, err=%v", v.vendor, got, err)
		}
	}
	stop := errors.New("client disconnected")
	if err := readEvents(strings.NewReader(text+done), "gemini", func(turn.Event) error { return stop }); err != stop {
		t.Error("lost cancellation")
	}
}
