package codex

import (
	"crypto/sha256"
	"io"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestReasoningBeforeAnswerOrTool(t *testing.T) {
	const start = `{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"id":"r","type":"reasoning"}}}` + "\n"
	const delta = `{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"t","turnId":"u","itemId":"r","delta":"private"}}` + "\n"
	const end = `{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"id":"r","type":"reasoning","summary":["private"]}}}` + "\n"
	const message = `{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"u","delta":"yes"}}
{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"type":"agentMessage","id":"a","phase":"final_answer","text":"yes"}}}
`
	const done = `{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"completed"}}}` + "\n"
	const tool = `{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"id":"c","type":"dynamicToolCall","tool":"nora_0","status":"inProgress","arguments":{}}}}
{"method":"item/tool/call","id":9,"params":{"threadId":"t","turnId":"u","callId":"c","tool":"nora_0","arguments":{}}}
`
	const pair = start + delta + end
	c := &catalog{calls: map[string]turn.Call{"nora_0": {Name: "read"}}}
	for _, tc := range []struct {
		name, prefix string
		allow        bool
	}{
		{"matched", pair, true},
		{"sequential", pair + strings.ReplaceAll(pair, `"r"`, `"r2"`), true},
		{"missing start", end, false},
		{"missing end", start, false},
		{"overlap", start + pair, false},
		{"wrong item", start + strings.Replace(end, `"r"`, `"z"`, 1), false},
		{"wrong thread", strings.ReplaceAll(pair, `"t"`, `"other"`), false},
		{"wrong turn", strings.ReplaceAll(pair, `"u"`, `"other"`), false},
		{"orphan delta", pair + delta, false},
		{"foreign delta", start + strings.Replace(delta, `"r"`, `"z"`, 1) + end, false},
		{"after message", message + pair, false},
		{"compaction", pair + `{"method":"thread/compacted","params":{"threadId":"t"}}` + "\n", false},
	} {
		for _, suffix := range []string{message + done, tool} {
			t.Run(tc.name, func(t *testing.T) {
				s := newRPC(io.Discard, strings.NewReader(tc.prefix+suffix))
				s.receipt = &turnReceipt{visible: sha256.New()}
				err := s.stream("t", "u", c, func(e turn.Event) error {
					if e.Delta != "yes" && e.Call == nil {
						t.Fatal("unexpected content")
					}
					return nil
				})
				held := s.pending != nil
				if err != nil || held != (tc.allow && suffix == tool) || s.receipt.valid() != (tc.allow && suffix != tool) ||
					(tc.allow && !s.receipt.paired) {
					t.Fatalf("err=%v held=%v valid=%v blocked=%q", err, held, s.receipt.valid(), s.receipt.blocked)
				}
			})
		}
	}
	for _, payload := range []string{message, tool, done} {
		s := newRPC(io.Discard, strings.NewReader(strings.ReplaceAll(payload, `"u"`, `"v"`)))
		if err := s.stream("t", "u", c, func(turn.Event) error { t.Fatal("foreign event"); return nil }); err != turn.ErrUnavailable {
			t.Fatalf("accepted wrong turn: %v", err)
		}
	}
}
