//go:build unix

package textcli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Measure Runner-side preparation and the actual stdin frame, excluding CLI
// startup, login checks and inference. Both cases receive identical history.
func BenchmarkAgyPrompt(b *testing.B) {
	q := agyQuestion()
	q.Instructions = strings.Repeat("Preserve all exported functions.\n", 256)
	q.Input[0] = turn.TextMessage("user", strings.Repeat("func example() string { return \"@example\" }\n", 3200))
	for range 8 {
		q = followAgy(q, "Update the example.")
	}
	first, err := (agyCheckpoint{}).prepare(q)
	if err != nil {
		b.Fatal(err)
	}
	prev := first.next
	prev.reply = sha256.Sum256([]byte("ok"))
	q = followAgy(q, "Add a test.")
	for _, tc := range []struct {
		name string
		prev agyCheckpoint
	}{{"full", agyCheckpoint{}}, {"continued", prev}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var size int
			for b.Loop() {
				prompt, err := tc.prev.prepare(q)
				if err != nil || prompt.reuse != (tc.prev.items > 0) {
					b.Fatal("wrong preparation path", err)
				}
				size = len(agyInput(prompt.input))
			}
			b.ReportMetric(float64(size), "stdin-B/op")
		})
	}
}

func TestAgyPromptDelta(t *testing.T) {
	q := agyQuestion()
	q.Instructions = "preserve this rule"
	q.Input[0] = turn.TextMessage("user", "first\nsecond")
	first, err := (agyCheckpoint{}).prepare(q)
	if err != nil || first.reuse || !bytes.Contains(first.input, []byte(q.Instructions)) {
		t.Fatal("missing full context", err)
	}
	prev := first.next
	prev.reply = sha256.Sum256([]byte("ok"))
	q = followAgy(q, "@file\n/command")
	p, err := prev.prepare(q)
	if err != nil || !p.reuse || string(bytes.TrimSpace(p.input)) != `{"messages":[{"role":"user","content":"\u0040file\n/command"}]}` {
		t.Fatal("expected just the escaped user message", err)
	}
	p.next.reply = sha256.Sum256([]byte("again\n"))
	third := q
	third.Input = append(third.Input, turn.TextMessage("assistant", "again\n"), turn.TextMessage("user", "more"))
	if next, err := p.next.prepare(third); err != nil || !next.reuse {
		t.Fatal("lost the second checkpoint", err)
	}
	for _, tc := range []struct {
		name string
		edit func(*turn.Request)
	}{
		{"model", func(r *turn.Request) { r.Model = "gemini-other" }},
		{"choice", func(r *turn.Request) { r.ToolChoice = "none" }},
		{"part boundaries", func(r *turn.Request) {
			r.Input[0] = json.RawMessage(`{"type":"message","role":"user","content":[{"type":"input_text","text":"first"},{"type":"input_text","text":"second"}]}`)
		}},
		{"assistant role", func(r *turn.Request) { r.Input[1] = turn.TextMessage("user", "ok") }},
		{"reply newline", func(r *turn.Request) { r.Input[1] = turn.TextMessage("assistant", "ok\n") }},
		{"new system message", func(r *turn.Request) { r.Input[2] = turn.TextMessage("system", "more") }},
		{"multiple messages", func(r *turn.Request) { r.Input = append(r.Input, turn.TextMessage("user", "more")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := q
			other.Input = slices.Clone(q.Input)
			tc.edit(&other)
			got, err := prev.prepare(other)
			full, fullErr := buildTranscript(other)
			if err != nil || fullErr != nil || got.reuse || !bytes.Equal(got.input, full) {
				t.Fatal("did not fall back to the full transcript", err, fullErr)
			}
		})
	}
	q.Tools = []json.RawMessage{json.RawMessage(`{"type":"function","name":"client"}`)}
	if got, err := prev.prepare(q); !errors.Is(err, turn.ErrInvalid) || got.reuse {
		t.Fatal("text continuation admitted tools", err)
	}
	q.Tools = nil
	for i := range q.Input {
		other := q
		other.Input = slices.Clone(q.Input)
		other.Input[i] = json.RawMessage(`{"type":"function_call_output","call_id":"x","output":"private"}`)
		if got, err := prev.prepare(other); !errors.Is(err, turn.ErrInvalid) || got.reuse {
			t.Fatal("text continuation admitted a tool result", i, err)
		}
	}
}
