package codex

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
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
	if text, ok := p.matches(q, c); !ok || len(text) != 1 || text[0] != "data" {
		t.Fatal("failed to continue the outstanding call")
	}
	for _, scope := range []string{"", "a", strings.Repeat("z", 64)} {
		other, forged := q, p
		other.Scope, forged.scope = scope, scope
		if _, ok := forged.matches(other, c); ok {
			t.Fatal("malformed scope")
		}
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

func TestOnlySingleDynamicCallMayWait(t *testing.T) {
	const start = `{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"type":"dynamicToolCall","id":"call","status":"inProgress","tool":"nora_0","arguments":{"x":1}}}}` + "\n"
	const call = `{"id":0,"method":"item/tool/call","params":{"threadId":"t","turnId":"u","tool":"nora_0","callId":"call","arguments":{"x":1}}}` + "\n"
	const text = `{"method":"item/agentMessage/delta","params":{"threadId":"t","delta":"partial"}}` + "\n"
	const compact = `{"method":"thread/compacted","params":{"threadId":"t"}}` + "\n"
	for _, tc := range []struct {
		name, input string
		wait        bool
	}{
		{"single", start + call, true},
		{"no start", call, false},
		{"duplicated", start + start + call, false},
		{"text", text + start + call, false},
		{"partial", strings.Replace(start, "dynamicToolCall", "agentMessage", 1) + start + call, false},
		{"namespace", start + strings.Replace(call, `"tool":`, `"namespace":"foo","tool":`, 1), false},
		{"compaction", compact + start + call, false},
		{"reasoning", strings.Replace(start, "dynamicToolCall", "reasoning", 1) + start + call, false},
		{"different turn", strings.Replace(start, `"u"`, `"v"`, 1) + call, false},
		{"different id", strings.Replace(start, `"call"`, `"other"`, 1) + call, false},
		{"different args", strings.Replace(start, `"x":1`, `"x":2`, 1) + call, false},
		{"invalid rpc id", start + strings.Replace(call, `"id":0`, `"id":null`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output strings.Builder
			s := newRPC(&output, strings.NewReader(tc.input))
			s.receipt = &turnReceipt{visible: sha256.New()}
			c := &catalog{calls: map[string]turn.Call{"nora_0": {Name: "read"}}}
			calls := 0
			if err := s.stream("t", "", c, func(e turn.Event) error {
				if e.Call != nil {
					calls++
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || (s.pending != nil) != tc.wait || s.retire == tc.wait || strings.Contains(output.String(), "turn/interrupt") == tc.wait {
				t.Fatal("unexpected tool handoff", s.pending, s.retire)
			}
		})
	}
}

func TestPendingToolLease(t *testing.T) {
	q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64), Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"read"}`)}, Input: []json.RawMessage{turn.TextMessage("user", "test"),
		json.RawMessage(`{"type":"function_call","call_id":"call","name":"read","arguments":"{}"}`),
		json.RawMessage(`{"type":"function_call_output","call_id":"call","output":"client reply"}`)}}
	c, _, err := prepare(q)
	if err != nil {
		t.Fatal(err)
	}
	pending := pendingTool{scope: q.Scope, items: 1, thread: "t", rpcID: 81, prefix: fingerprint(q, c, q.Input[:1]), call: toolDigest(turn.Call{ID: "call", Name: "read", Arguments: "{}"})}
	const ok = `{"id":1,"result":{"account":{"type":"chatgpt","email":"test@example.org"}}}` + "\n"
	const done = `{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"completed"}}}` + "\n"
	const delta = `{"method":"item/agentMessage/delta","params":{"threadId":"t","delta":"done"}}` + "\n"
	for _, tc := range []struct {
		name, input string
		reply       bool
		want        error
	}{
		{"match", ok + delta + done, true, nil},
		{"switched", strings.Replace(ok, "test@example", "other@example", 1), false, errMismatch},
		{"stale", done + ok + delta + done, false, turn.ErrUnavailable},
		{"rejected", ok + delta, true, turn.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output strings.Builder
			s := newRPC(&output, strings.NewReader(tc.input))
			s.pending = &pending
			closed := false
			r := Runner{Account: "test@example.org"}.WithReuse()
			defer r.Close()
			r.slot.proc = &process{rpc: s, uses: 1, cancel: func() {}, close: func() { closed = true }}
			err := r.Run(t.Context(), q, func(turn.Event) error { return nil })
			if !errors.Is(err, tc.want) || closed != (tc.want != nil) {
				t.Fatalf("err=%v, closed=%v", err, closed)
			}
			wire := output.String()
			count := 0
			if tc.reply {
				count = 1
			}
			if !strings.Contains(wire, "account/read") || strings.Contains(wire, "turn/start") || strings.Contains(wire, "inject_items") || strings.Count(wire, "client reply") != count || strings.Contains(wire, `"id":81`) != tc.reply {
				t.Fatalf("unexpected RPCs %s", wire)
			}
		})
	}
}

func TestOtherBorrowerRetiresPendingTool(t *testing.T) {
	// Disable process launch. A fresh start fails before touching a profile.
	t.Setenv("CODEX_HOME", "")
	for _, probe := range []bool{false, true} {
		var output strings.Builder
		s := newRPC(&output, strings.NewReader(""))
		s.pending = &pendingTool{scope: strings.Repeat("a", 64)}
		closed := false
		r := Runner{}.WithReuse()
		r.slot.proc = &process{rpc: s, uses: 1, cancel: func() {}, close: func() { closed = true }}
		var err error
		if probe {
			err = r.withServer(t.Context(), func(*rpc) error { t.Fatal("old process borrowed"); return nil })
		} else {
			q := turn.Request{Scope: strings.Repeat("b", 64), Model: "m", Input: []json.RawMessage{turn.TextMessage("user", "test")}}
			err = r.Run(t.Context(), q, func(turn.Event) error { t.Fatal("unexpected event"); return nil })
		}
		if err != turn.ErrUnavailable || !closed || r.slot.proc != nil || output.Len() != 0 {
			t.Fatalf("probe=%v err=%v closed=%v unexpected RPC=%q", probe, err, closed, output.String())
		}
	}
}

func TestToolOutputBlocks(t *testing.T) {
	const valid = `[{"type":"input_text","text":"a"},{"type":"input_text","text":"b"}]`
	got, ok := toolTexts(json.RawMessage(valid))
	if !ok || len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatal("lost output boundaries")
	}
	for _, bad := range []string{`[]`, `null`, `[null]`, `[{"type":"input_text","text":null}]`,
		strings.Replace(valid, "input_text", "input_image", 1),
		strings.Replace(valid, `"b"`, `"b","other":true`, 1)} {
		if _, ok := toolTexts(json.RawMessage(bad)); ok {
			t.Fatal("lossy result accepted")
		}
	}
}
