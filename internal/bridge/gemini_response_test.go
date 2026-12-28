package bridge

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestGeminiResponse(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		rec := httptest.NewRecorder()
		enc := NewGemini(&Stream{Writer: rec}, "luna", streaming)
		in, out, cached := int64(10), int64(4), int64(0)
		for i, ev := range []turn.Event{
			{Delta: "雪"},
			{Delta: " 雁\n"},
			{Call: &turn.Call{ID: "c", Name: "read", Arguments: `{"size":9007199254740993}`}},
			{Usage: &telemetry.Usage{Input: &in, Output: &out, Cached: &cached}},
		} {
			if err := enc.Emit(ev); err != nil {
				t.Fatal(err)
			}
			if i == 0 && rec.Flushed != streaming {
				t.Fatalf("first delta flushed = %t, streaming = %t", rec.Flushed, streaming)
			}
		}
		if strings.Contains(rec.Body.String(), "functionCall") || strings.Contains(rec.Body.String(), "finishReason") {
			t.Fatalf("premature terminal output %s", rec.Body)
		}
		if err := enc.Finish(); err != nil {
			t.Fatal(err)
		}
		final := rec.Body.String()
		wantText := "雪 雁\n"
		if streaming {
			frames := strings.Split(final, "\n\n")
			if len(frames) != 4 || frames[3] != "" ||
				!strings.HasPrefix(frames[0], "data: ") || !strings.Contains(frames[0], `"text":"雪"`) ||
				!strings.HasPrefix(frames[1], "data: ") || !strings.Contains(frames[1], `"text":" 雁\n"`) {
				t.Fatalf("bad frames %q", frames)
			}
			final = strings.TrimPrefix(frames[2], "data: ")
			wantText = ""
		}
		var response struct {
			ModelVersion string
			Candidates   []struct {
				FinishReason string
				Content      struct {
					Role  string
					Parts []struct {
						Text         string
						FunctionCall struct {
							ID, Name string
							Args     json.RawMessage
						}
					}
				}
			}
			UsageMetadata map[string]int64
		}
		if json.Unmarshal([]byte(final), &response) != nil || response.ModelVersion != "luna" || len(response.Candidates) != 1 {
			t.Fatalf("bad final response %s", final)
		}
		c := response.Candidates[0]
		p := c.Content.Parts
		if c.FinishReason != "STOP" || c.Content.Role != "model" || len(p) == 0 || p[0].Text != wantText {
			t.Fatalf("bad candidate %s", final)
		}
		call := p[len(p)-1].FunctionCall
		if call.ID != "c" || call.Name != "read" || string(call.Args) != `{"size":9007199254740993}` {
			t.Fatalf("bad function call %s", final)
		}
		u := response.UsageMetadata
		if v, ok := u["cachedContentTokenCount"]; !ok || v != 0 || u["promptTokenCount"] != 10 || u["candidatesTokenCount"] != 4 || u["totalTokenCount"] != 14 {
			t.Fatalf("bad usage %s", final)
		}
	}
}

func TestGeminiStreamFailure(t *testing.T) {
	rec := httptest.NewRecorder()
	enc := NewGemini(&Stream{Writer: rec}, "luna", true)
	if err := enc.Emit(turn.Event{Delta: "partial"}); err != nil {
		t.Fatal(err)
	}
	if err := enc.Fail(errors.New("private upstream detail")); err != nil {
		t.Fatal(err)
	}
	wire := rec.Body.String()
	if !strings.Contains(wire, `data: {"error":`) || strings.Contains(wire, "private") || strings.Contains(wire, "STOP") {
		t.Fatalf("bad error frame %s", wire)
	}
}
