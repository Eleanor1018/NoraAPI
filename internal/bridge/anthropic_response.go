package bridge

import (
	"crypto/rand"
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type anthropicEncoder struct {
	w        *Stream
	model    string
	stream   bool
	text     strings.Builder // Non-streaming only.
	textOpen bool
	call     *turn.Call
	usage    telemetry.Usage
}

func NewAnthropic(w *Stream, model string, stream bool) Encoder {
	return &anthropicEncoder{w: w, model: model, stream: stream}
}

// Codex reports cached tokens within input. Messages reports them separately.
// Usage arrives late, so the opening snapshot can still be zero.
func (a *anthropicEncoder) tokens() map[string]int64 {
	u := a.usage
	out := map[string]int64{"input_tokens": 0, "output_tokens": 0}
	if u.Input != nil {
		out["input_tokens"] = *u.Input
	}
	if u.Output != nil {
		out["output_tokens"] = *u.Output
	}
	if u.Cached != nil && (u.Input == nil || *u.Cached <= *u.Input) {
		out["cache_read_input_tokens"] = *u.Cached
		if u.Input != nil {
			out["input_tokens"] -= *u.Cached
		}
	}
	return out
}

func (a *anthropicEncoder) message(content []any, reason any) map[string]any {
	return map[string]any{
		"type": "message", "id": "msg_" + rand.Text(), "role": "assistant", "model": a.model,
		"content": content, "stop_reason": reason, "stop_sequence": nil, "usage": a.tokens(),
	}
}

func (a *anthropicEncoder) send(kind string, fields map[string]any) error {
	fields["type"] = kind
	return a.w.SSE(kind, fields)
}

func (a *anthropicEncoder) start() error {
	if a.w.Started() {
		return nil
	}
	return a.send("message_start", map[string]any{"message": a.message([]any{}, nil)})
}

func (a *anthropicEncoder) Emit(ev turn.Event) error {
	if u := ev.Usage; u != nil {
		if u.Input != nil {
			a.usage.Input = u.Input
		}
		if u.Output != nil {
			a.usage.Output = u.Output
		}
		if u.Cached != nil {
			a.usage.Cached = u.Cached
		}
	}
	// A client may execute a complete tool block immediately. Only send it
	// after the transport has confirmed a successful terminal frame.
	if ev.Call != nil {
		a.call = ev.Call
	}
	if !a.stream {
		a.text.WriteString(ev.Delta)
		return nil
	}
	if ev.Delta == "" && !ev.KeepAlive {
		return nil
	}
	if err := a.start(); err != nil {
		return err
	}
	if ev.Delta == "" {
		return a.send("ping", map[string]any{})
	}
	if !a.textOpen {
		block := map[string]string{"type": "text", "text": ""}
		if err := a.send("content_block_start", map[string]any{"index": 0, "content_block": block}); err != nil {
			return err
		}
		a.textOpen = true
	}
	delta := map[string]string{"type": "text_delta", "text": ev.Delta}
	return a.send("content_block_delta", map[string]any{"index": 0, "delta": delta})
}

func (a *anthropicEncoder) Finish() error {
	reason := "end_turn"
	var tool map[string]any
	if c := a.call; c != nil {
		reason = "tool_use"
		tool = map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": json.RawMessage(c.Arguments)}
	}
	if !a.stream {
		content := make([]any, 0, 2)
		if a.text.Len() != 0 {
			content = append(content, map[string]string{"type": "text", "text": a.text.String()})
		}
		if tool != nil {
			content = append(content, tool)
		}
		return a.w.JSON(a.message(content, reason))
	}
	if err := a.start(); err != nil {
		return err
	}
	index := 0
	if a.textOpen {
		if err := a.send("content_block_stop", map[string]any{"index": index}); err != nil {
			return err
		}
		index++
	}
	if tool != nil {
		tool["input"] = struct{}{}
		if err := a.send("content_block_start", map[string]any{"index": index, "content_block": tool}); err != nil {
			return err
		}
		delta := map[string]string{"type": "input_json_delta", "partial_json": a.call.Arguments}
		if err := a.send("content_block_delta", map[string]any{"index": index, "delta": delta}); err != nil {
			return err
		}
		if err := a.send("content_block_stop", map[string]any{"index": index}); err != nil {
			return err
		}
	}
	delta := map[string]any{"stop_reason": reason, "stop_sequence": nil}
	if err := a.send("message_delta", map[string]any{"delta": delta, "usage": a.tokens()}); err != nil {
		return err
	}
	return a.send("message_stop", map[string]any{})
}

func (a *anthropicEncoder) Fail(error) error {
	return a.send("error", map[string]any{"error": map[string]string{"type": "api_error", "message": "Generation failed"}})
}
