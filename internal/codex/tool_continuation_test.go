package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestPendingToolRequiresExactAppend(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	const invocation = `{"id":"fc_test","type":"function_call","call_id":"local","name":"read","arguments":"{\"path\":\"README\"}","status":"completed"}`
	const output = `{"type":"function_call_output","call_id":"local","output":"data","internal_chat_message_metadata_passthrough":{"turn_id":"client"}}`
	q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64), Instructions: "help", Effort: "low", Tools: []json.RawMessage{raw(`{"type":"function","name":"read"}`), raw(`{"type":"function","name":"write"}`)}, Input: []json.RawMessage{turn.TextMessage("user", "please read it")}}
	c, _, err := prepare(q)
	if err != nil {
		t.Fatal(err)
	}
	p := pendingTool{scope: q.Scope, items: len(q.Input), prefix: fingerprint(q, c, q.Input), call: toolDigest(turn.Call{Name: "read", ID: "local", Arguments: `{"path":"README"}`})}
	q.Input = append(q.Input, raw(invocation), raw(output))
	if text, ok := p.matches(q, c); !ok || text != "data" {
		t.Fatal("failed to continue the outstanding call")
	}
	for name, mutate := range map[string]func(*turn.Request){
		"scope":        func(r *turn.Request) { r.Scope = strings.Repeat("b", 64) },
		"unscoped":     func(r *turn.Request) { r.Scope = "" },
		"model":        func(r *turn.Request) { r.Model = "different" },
		"effort":       func(r *turn.Request) { r.Effort = "high" },
		"instructions": func(r *turn.Request) { r.Instructions = "other" },
		"choice":       func(r *turn.Request) { r.ToolChoice = "none" },
		"tools":        func(r *turn.Request) { r.Tools = r.Tools[:1] },
		"history":      func(r *turn.Request) { r.Input[0] = turn.TextMessage("user", "edited") },
		"name":         func(r *turn.Request) { r.Input[1] = raw(strings.Replace(invocation, "read", "write", 1)) },
		"namespace": func(r *turn.Request) {
			r.Input[1] = raw(strings.Replace(invocation, `"name"`, `"namespace":"other","name"`, 1))
		},
		"arguments":  func(r *turn.Request) { r.Input[1] = raw(strings.Replace(invocation, "README", "OTHER", 1)) },
		"call_id":    func(r *turn.Request) { r.Input[1] = raw(strings.Replace(invocation, "local", "other", 1)) },
		"result_id":  func(r *turn.Request) { r.Input[2] = raw(strings.Replace(output, "local", "other", 1)) },
		"incomplete": func(r *turn.Request) { r.Input[1] = raw(strings.Replace(invocation, "completed", "incomplete", 1)) },
		"extra":      func(r *turn.Request) { r.Input[1] = raw(strings.Replace(invocation, `"id"`, `"unknown":true,"id"`, 1)) },
		"nontext":    func(r *turn.Request) { r.Input[2] = raw(strings.Replace(output, `"data"`, `[]`, 1)) },
		"null":       func(r *turn.Request) { r.Input[2] = raw(strings.Replace(output, `"data"`, `null`, 1)) },
		"branch":     func(r *turn.Request) { r.Input = append(r.Input, turn.TextMessage("user", "new")) },
	} {
		t.Run(name, func(t *testing.T) {
			other := q
			other.Input = append([]json.RawMessage(nil), q.Input...)
			mutate(&other)
			if _, ok := p.matches(other, c); ok {
				t.Fatal("unsafe tool continuation")
			}
		})
	}
}
