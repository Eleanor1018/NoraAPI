package codex

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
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
