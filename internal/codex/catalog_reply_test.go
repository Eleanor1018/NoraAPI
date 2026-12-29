package codex

import (
	"crypto/sha256"
	"encoding/json"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestCheckpointShorthandAssistant(t *testing.T) {
	first := turn.TextMessage("user", "question")
	next := turn.TextMessage("user", "next")
	req := turn.Request{Model: "a", Input: []json.RawMessage{first}}
	c, h, err := prepare(req)
	if err != nil {
		t.Fatal(err)
	}
	p := checkpoint{thread: "t", items: 1, prefix: fingerprint(req, c, h), reply: sha256.Sum256([]byte("yes"))}

	for _, tc := range []struct {
		name  string
		reply string
		match bool
	}{
		{"short", `{"role":"assistant","content":"yes"}`, true},
		{"completed", `{"type":"message","role":"assistant","content":"yes","status":"completed","phase":"final_answer","id":"out"}`, true},
		{"array", `{"role":"assistant","content":[{"type":"output_text","text":"yes"}]}`, true},
		{"unfinished", `{"type":"message","role":"assistant","content":"yes","status":"incomplete"}`, false},
		{"intermediate", `{"role":"assistant","content":"yes","phase":"commentary"}`, false},
		{"extension", `{"role":"assistant","content":"yes","tool_calls":[]}`, false},
		{"array extension", `{"role":"assistant","content":[{"type":"output_text","text":"yes"}],"extra":"unknown"}`, false},
		{"array in progress", `{"role":"assistant","content":[{"type":"output_text","text":"yes"}],"status":"in_progress"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req.Input = []json.RawMessage{first, json.RawMessage(tc.reply), next}
			c, history, err := prepare(req)
			if err != nil || len(history) != 3 {
				t.Fatalf("full-history fallback unavailable: %v", err)
			}
			if got := p.matches(req, c, history); got != tc.match {
				t.Fatalf("matches = %v, want %v", got, tc.match)
			}
		})
	}
}
