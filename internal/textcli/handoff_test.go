package textcli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestBindClientResult(t *testing.T) {
	q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64), Tools: []json.RawMessage{json.RawMessage(`{"name":"read"}`)}, Input: []json.RawMessage{turn.TextMessage("user", "question")}}
	h, err := checkpoint(q, turn.Call{ID: "c", Name: "read", Arguments: `{"n":1}`})
	if err != nil {
		t.Fatal(err)
	}
	q.Input = append(q.Input, json.RawMessage(`{"type":"function_call","call_id":"c","name":"read","arguments":"{\"n\":1}"}`), json.RawMessage(`{"type":"function_call_output","call_id":"c","output":"OK"}`))
	if out, err := h.output(q); err != nil || out != "OK" {
		t.Fatalf("round trip %q %v", out, err)
	}
	for _, edit := range []func(*turn.Request){
		func(r *turn.Request) { r.Scope = strings.Repeat("b", 64) },
		func(r *turn.Request) { r.Model = "other" },
		func(r *turn.Request) { r.Tools = nil },
		func(r *turn.Request) { r.Instructions = "other" },
		func(r *turn.Request) { r.Input[0] = turn.TextMessage("user", "rewrite") },
		func(r *turn.Request) {
			r.Input[1] = json.RawMessage(`{"type":"function_call","call_id":"c","name":"read","arguments":"{}"}`)
		},
		func(r *turn.Request) {
			r.Input[2] = json.RawMessage(`{"type":"function_call_output","call_id":"d","output":"OK"}`)
		},
		func(r *turn.Request) { r.Input = append(r.Input, r.Input[2]) },
	} {
		r := q
		r.Input = append([]json.RawMessage(nil), q.Input...)
		edit(&r)
		if _, err := h.output(r); err == nil {
			t.Fatal("accepted unrelated tool result")
		}
	}
}
