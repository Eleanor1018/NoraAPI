package codex

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestCheckpointRequiresExactAppend(t *testing.T) {
	msg := turn.TextMessage
	req := turn.Request{Instructions: "brief", Model: "a", Effort: "low", Input: []json.RawMessage{
		msg("user", "1 < 2?"), msg("assistant", "yes"), msg("user", "and 2 < 3?"),
	}}
	c, history, err := prepare(req)
	if err != nil {
		t.Fatal(err)
	}
	p := checkpoint{thread: "test", items: 1, prefix: fingerprint(req, c, history[:1]), reply: sha256.Sum256([]byte("yes"))}
	if !p.matches(req, c, history) {
		t.Fatal("exact continuation missed")
	}
	for name, change := range map[string]func(*turn.Request){
		"model":        func(r *turn.Request) { r.Model = "b" },
		"instructions": func(r *turn.Request) { r.Instructions = "long" },
		"effort":       func(r *turn.Request) { r.Effort = "high" },
		"tools": func(r *turn.Request) {
			r.Tools = []json.RawMessage{json.RawMessage(`{"type":"function","name":"lookup","parameters":{"type":"object"}}`)}
		},
		"tool choice": func(r *turn.Request) { r.ToolChoice = "none" },
		"edit":        func(r *turn.Request) { r.Input[0] = msg("user", "changed") },
		"branch":      func(r *turn.Request) { r.Input[1] = msg("assistant", "no") },
		"unfinished": func(r *turn.Request) {
			r.Input[1] = json.RawMessage(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"yes"}],"status":"incomplete"}`)
		},
		"extension": func(r *turn.Request) {
			r.Input[1] = json.RawMessage(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"yes","extra":"hidden"}]}`)
		},
		"developer": func(r *turn.Request) { r.Input[2] = msg("developer", "change") },
		"repeat":    func(r *turn.Request) { r.Input = r.Input[:1] },
		"multiple":  func(r *turn.Request) { r.Input = append(r.Input, msg("user", "more")) },
	} {
		t.Run(name, func(t *testing.T) {
			other := req
			other.Input = append([]json.RawMessage(nil), req.Input...)
			change(&other)
			cat, items, err := prepare(other)
			if err != nil {
				t.Fatal(err)
			}
			if p.matches(other, cat, items) {
				t.Fatal("unsafe reuse")
			}
		})
	}
}

func TestReceiptRequiresOneCompleteVisibleAnswer(t *testing.T) {
	const answer = `{"threadId":"t","item":{"type":"agentMessage","phase":"final_answer","text":"yes"}}`
	for _, extra := range []string{"", answer, `{"threadId":"t","item":{"type":"reasoning"}}`, `{"threadId":"t","item":{"type":"agentMessage","phase":"commentary","text":"yes"}}`, `{"threadId":"other","item":{"type":"agentMessage","text":"yes"}}`} {
		r := turnReceipt{visible: sha256.New()}
		r.visible.Write([]byte("ye"))
		if extra != "" {
			r.observe("t", json.RawMessage(extra), true)
		}
		r.observe("t", json.RawMessage(answer), true)
		if r.valid() {
			t.Fatal("reply did not match stream")
		}
		r.visible.Write([]byte("s"))
		if r.valid() != (extra == "") {
			t.Errorf("unexpected result with extra event %q", extra)
		}
	}
}

func TestCheckpointDecisionMatchesSavedState(t *testing.T) {
	const wire = `{"id":1,"result":{"model":"m","thread":{"id":"t"}}}
{"id":2,"result":{}}
{"id":3,"result":{"turn":{"id":"u"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"u","delta":"yes"}}
{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"type":"agentMessage","text":"yes"}}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"completed"}}}
`
	for status, want := range map[string]string{"completed": "text", "incomplete": "unknown"} {
		q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64), Input: []json.RawMessage{
			json.RawMessage(`{"role":"assistant","status":"` + status + `","content":"ok"}`), turn.TextMessage("user", "repeat")}}
		c, h, err := prepare(q)
		if err != nil {
			t.Fatal(err)
		}
		s := newRPC(io.Discard, strings.NewReader(wire))
		s.path = &telemetry.RunnerPath{}
		err = s.continueTurn(q, c, h, nil, func(turn.Event) error { return nil })
		_, saved := s.threads[q.Scope]
		if err != nil || s.path.Decision != want || saved != (want == "text") {
			t.Fatalf("status=%s decision=%s saved=%t err=%v", status, s.path.Decision, saved, err)
		}
	}
}
