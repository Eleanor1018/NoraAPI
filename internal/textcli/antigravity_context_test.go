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

// Spread the same text over many ordinary messages below the per-item
// normalization limit. Re-encode the retained prefix outside the timer.
func BenchmarkAgyReserializedHistory(b *testing.B) {
	q := agyQuestion()
	text := strings.Repeat("func example() string { return \"@example\" }\n", 200)
	q.Input[0] = turn.TextMessage("user", text)
	for range 8 {
		q.Input = append(q.Input, turn.TextMessage("assistant", text), turn.TextMessage("user", text))
	}
	first, err := (agyCheckpoint{}).prepare(q)
	if err != nil {
		b.Fatal(err)
	}
	prev := first.next
	prev.reply = sha256.Sum256([]byte("ok"))
	for _, tc := range []struct {
		name            string
		reorder, escape bool
	}{
		{"original", false, false},
		{"reordered", true, false},
		{"escaped", false, true},
		{"reordered-escaped", true, true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := q
			req.Input = slices.Clone(q.Input)
			var historyBytes int
			for i, raw := range q.Input {
				if tc.reorder {
					// Map encoding sorts both message and content-part fields.
					var obj map[string]any
					if err := json.Unmarshal(raw, &obj); err != nil {
						b.Fatal(err)
					}
					encoded, err := json.Marshal(obj)
					if err != nil {
						b.Fatal(err)
					}
					raw = encoded
				}
				if tc.escape {
					raw = bytes.ReplaceAll(raw, []byte("@"), []byte(`\u0040`))
				}
				if !bytes.Equal(agyHistoryItem(raw), q.Input[i]) || bytes.Equal(raw, q.Input[i]) != (!tc.reorder && !tc.escape) {
					b.Fatal("unexpected fixture encoding")
				}
				req.Input[i] = raw
				historyBytes += len(raw)
			}
			req = followAgy(req, "Add a test.")
			b.ReportAllocs()
			var size int
			for b.Loop() {
				prompt, err := prev.prepare(req)
				if err != nil || !prompt.reuse {
					b.Fatal("lost equivalent history", err)
				}
				size = len(agyInput(prompt.input))
			}
			b.ReportMetric(float64(historyBytes), "history-B/op")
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

func TestAgyEquivalentHistory(t *testing.T) {
	// Gateways compact JSON, but SDKs do not preserve object order or escapes.
	const a = `{"type":"message","role":"user","content":[{"type":"input_text","text":"first\nsecond"},{"type":"input_text","text":"雪"}]}`
	const b = `{ "content": [ { "text":"first\nsecond", "type":"input_text" }, {"type":"input_text","text":"\u96ea"} ], "role":"user","type":"message" }`
	q := agyQuestion()
	q.Input = []json.RawMessage{json.RawMessage(a), json.RawMessage(`{"role":"assistant","content":"yes"}`), turn.TextMessage("user", "unchanged")}
	first, err := (agyCheckpoint{}).prepare(q)
	if err != nil {
		t.Fatal(err)
	}
	prev := first.next
	prev.reply = sha256.Sum256([]byte("ok"))
	q = followAgy(q, "continue")
	q.Input[0] = json.RawMessage(b)
	q.Input[1] = json.RawMessage(`{"content":"y\u0065s","role":"assistant"}`)
	second, err := prev.prepare(q)
	if err != nil || !second.reuse || bytes.Contains(second.input, []byte("first")) {
		t.Fatal("lost continuation after equivalent encoding", err)
	}
	second.next.reply = sha256.Sum256([]byte("ok"))
	third := followAgy(q, "and continue")
	third.Input[0] = json.RawMessage(a)
	third.Input[3] = json.RawMessage(`{"role":"assistant","content":[{"text":"ok","type":"output_text"}],"type":"message"}`)
	if p, err := second.next.prepare(third); err != nil || !p.reuse {
		t.Fatal("lost incremental checkpoint", err)
	}
	for _, changed := range []string{
		strings.Replace(a, "first", "edit", 1),
		strings.Replace(a, "user", "developer", 1),
		strings.Replace(a, "message", "function_call", 1),
		strings.Replace(a, `"type":"message"`, `"id":"new","type":"message"`, 1),
		strings.Replace(a, `"type":"message"`, `"type":"function_call","type":"message"`, 1),
		strings.Replace(a, `"role":"user"`, `"Role":"developer","role":"user"`, 1),
		strings.Replace(a, `"text":"雪"`, `"text":"other","text":"雪"`, 1),
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"first"},{"type":"input_text","text":"second\n雪"}]}`,
	} {
		q.Input[0] = json.RawMessage(changed)
		if got, _ := prev.prepare(q); got.reuse {
			t.Fatal("resumed an altered history", changed)
		}
	}
}

func TestAgyUnfamiliarItemsStayExact(t *testing.T) {
	for _, raw := range []string{
		`{"content":"message","role":"user","role":"user"}`,
		`{"content":"message","Role":"user","role":"user"}`,
		`{"content":"message","role":"user","id":1}`,
		`{"content":"message","role":"user"}{}`,
		`{"content":"\uD800","role":"user"}`,
		`{"content":[{"text":"a","te\u0078t":"b","type":"input_text"}],"role":"user"}`,
		`{"content":"` + strings.Repeat("large", 4096) + `","role":"user"}`,
	} {
		if !bytes.Equal(agyHistoryItem([]byte(raw)), []byte(raw)) {
			t.Fatal("normalized an ambiguous or oversized item")
		}
	}
}

func TestAgyReserializedHistoryRetainsProcess(t *testing.T) {
	r := agyProcessFixture(t)
	run := func(q turn.Request, want int64) {
		t.Helper()
		var cached int64 = -1
		err := r.Run(t.Context(), q, func(e turn.Event) error {
			if e.Usage != nil && e.Usage.Cached != nil {
				cached = *e.Usage.Cached
			}
			return nil
		})
		if err != nil || cached != want {
			t.Fatal("wrong continuation", err, cached, want)
		}
	}
	q := agyQuestion()
	run(q, 0)
	original := r.slot.p
	q = followAgy(q, "second")
	q.Input[0] = json.RawMessage(`{"content":[{"text":"\u006friginal","type":"input_text"}],"role":"user","type":"message"}`)
	run(q, 8)
	if r.slot.p != original {
		t.Fatal("recreated CLI on equivalent history")
	}
	q = followAgy(q, "third")
	q.Input[0] = json.RawMessage(`{"content":[{"text":"original","type":"input_text"}],"role":"developer","type":"message"}`)
	run(q, 0)
	if r.slot.p == original {
		t.Fatal("reused CLI after role change")
	}
}
