package bridge

import (
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type geminiEncoder struct {
	w      *Stream
	model  string
	stream bool
	text   strings.Builder
	call   *turn.Call
	usage  *telemetry.Usage
}

// NewGemini encodes one generateContent response or its stream of chunks.
func NewGemini(w *Stream, model string, stream bool) Encoder {
	return &geminiEncoder{w: w, model: model, stream: stream}
}

func (g *geminiEncoder) Emit(ev turn.Event) error {
	if ev.KeepAlive && g.stream && ev.Delta == "" && ev.Call == nil {
		return g.w.Heartbeat()
	}
	if ev.Usage != nil {
		g.usage = telemetry.NormalizeUsage(ev.Usage, true)
	}
	if ev.Call != nil {
		// A client may act on a functionCall immediately. Release it only
		// once the Runner has confirmed this turn completed successfully.
		call := *ev.Call
		g.call = &call
	}
	if ev.Delta != "" {
		if g.stream {
			return g.write(ev.Delta, false)
		}
		g.text.WriteString(ev.Delta)
	}
	return nil
}

func (g *geminiEncoder) Finish() error {
	return g.write(g.text.String(), true)
}

func (g *geminiEncoder) write(text string, final bool) error {
	parts := make([]map[string]any, 0, 2)
	if text != "" {
		parts = append(parts, map[string]any{"text": text})
	}
	if c := g.call; final && c != nil {
		parts = append(parts, map[string]any{"functionCall": map[string]any{
			"id": c.ID, "name": c.Name, "args": json.RawMessage(c.Arguments),
		}})
	}
	candidate := map[string]any{
		"index":   0,
		"content": map[string]any{"role": "model", "parts": parts},
	}
	response := map[string]any{"modelVersion": g.model, "candidates": []any{candidate}}
	if final {
		candidate["finishReason"] = "STOP"
		if u := g.usage; u != nil {
			response["usageMetadata"] = struct {
				Input  *int64 `json:"promptTokenCount,omitempty"`
				Output *int64 `json:"candidatesTokenCount,omitempty"`
				Cached *int64 `json:"cachedContentTokenCount,omitempty"`
				Total  *int64 `json:"totalTokenCount,omitempty"`
			}{u.Input, u.Output, u.Cached, u.Total}
		}
	}
	if g.stream {
		return g.w.SSE("", response)
	}
	return g.w.JSON(response)
}

func (g *geminiEncoder) Fail(error) error {
	return g.w.SSE("", map[string]any{"error": map[string]any{
		"code": 503, "status": "UNAVAILABLE", "message": "Generation interrupted",
	}})
}
