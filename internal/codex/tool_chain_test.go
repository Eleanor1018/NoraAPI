package codex

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const ack = `{"threadId":"t","turnId":"u","item":{"type":"dynamicToolCall","id":"a","tool":"nora_0","arguments":{},"status":"completed","success":true,"contentItems":[{"type":"inputText","text":"first"},{"type":"inputText","text":"second"}]}}`

func TestToolReturnRequiresExactCompletion(t *testing.T) {
	offer := &toolOffer{turn: "u", id: sha256.Sum256([]byte("a")), alias: "nora_0", args: sha256.Sum256([]byte("{}"))}
	for _, tc := range []struct{ from, to string }{
		{"", ""}, {`"t"`, `"s"`}, {`"u"`, `"v"`}, {`"a"`, `"b"`}, {"nora_0", "nora_1"},
		{"true", "false"}, {"completed", "failed"}, {"{}", `{"x":1}`}, {"first", "second"}, {"inputText", "image"},
		{`"first"`, `null`}, {`"second"`, `"second","extra":0`}, {`,"contentItems"`, `,"namespace":"other","contentItems"`},
	} {
		r := turnReceipt{turnID: "u", returning: &toolReturn{offer: offer, parts: []inputText{{"inputText", "first"}, {"inputText", "second"}}}}
		r.observe("t", json.RawMessage(strings.Replace(ack, tc.from, tc.to, 1)), true)
		if (r.returning == nil && r.blocked == "") != (tc.from == "") {
			t.Fatalf("accepted inconsistent acknowledgement %q: %s", tc.from, r.blocked)
		}
	}
}

func TestSecondToolRequiresUnambiguousHandoff(t *testing.T) {
	const done = `{"method":"item/completed","params":` + ack + "}\n"
	const tool = `{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"type":"dynamicToolCall","id":"b","tool":"nora_0","arguments":{},"status":"inProgress"}}}
{"id":12,"method":"item/tool/call","params":{"threadId":"t","turnId":"u","callId":"b","tool":"nora_0","arguments":{}}}
`
	for _, tc := range []struct {
		name, events string
		wait, fail   bool
	}{
		{"complete", done + tool, true, false},
		{"orphan", tool, false, false},
		{"wrong echo", strings.Replace(done, "first", "changed", 1) + tool, false, false},
		{"duplicate completion", done + done + tool, false, false},
		{"repeated call id", done + strings.ReplaceAll(tool, `"b"`, `"a"`), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newRPC(io.Discard, strings.NewReader(tc.events))
			c := &catalog{calls: map[string]turn.Call{"nora_0": {Name: "read"}}}
			id := sha256.Sum256([]byte("a"))
			s.pending = &pendingTool{thread: "t", turnID: "u", rpcID: 11,
				offer: &toolOffer{id: id, alias: "nora_0", args: sha256.Sum256([]byte("{}"))},
				used:  map[[sha256.Size]byte]bool{id: true}}
			s.receipt = &turnReceipt{visible: sha256.New()}
			calls := 0
			err := s.resumeTool([]string{"first", "second"}, c, func(e turn.Event) error { calls++; return nil })
			if (err != nil) != tc.fail || (s.pending != nil) != tc.wait || (calls == 1) == tc.fail || (!tc.fail && s.retire == tc.wait) {
				t.Fatalf("wait=%t calls=%d retire=%t err=%v", s.pending != nil, calls, s.retire, err)
			}
		})
	}
}
