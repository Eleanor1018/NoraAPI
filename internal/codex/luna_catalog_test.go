package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const lunaNamespace = `{"type":"namespace","name":"functions","tools":[
    {"type":"custom","name":"exec","description":"Client action","format":{"type":"grammar","syntax":"lark","definition":"test"}},
    {"type":"function","name":"wait","description":"Wait for the client","parameters":{"type":"object","properties":{"id":{"type":"string"}}}},
    {"type":"function","name":"shell"}
]}`

func TestLunaClientToolNames(t *testing.T) {
	initial := json.RawMessage(`{"type":"additional_tools","tools":[` + lunaNamespace + `]}`)
	q := turn.Request{Model: "gpt-5.6-luna", Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"exec"}`)}, Input: []json.RawMessage{
		initial, turn.TextMessage("user", "check"),
		json.RawMessage(`{"type":"custom_tool_call","namespace":"functions","name":"exec","call_id":"a","input":"sample"}`),
		json.RawMessage(`{"type":"function_call","namespace":"functions","name":"wait","call_id":"b","arguments":"{}"}`),
	}}
	c, h, err := prepare(q)
	if err != nil || len(c.functions) != 4 || len(c.calls) != 4 || len(h) != 3 {
		t.Fatal("catalog", err)
	}
	for i, alias := range []string{"nora_0", "nora_1", "nora_2", "nora_3"} {
		if c.functions[i].Name != alias {
			t.Fatalf("tool %d: got %q, want %q", i, c.functions[i].Name, alias)
		}
	}
	if !strings.HasPrefix(c.functions[1].Description, "functions.exec — Call nora_1 ") || !strings.Contains(c.functions[1].Description, "Client action") || !strings.Contains(c.functions[1].Description, `"syntax":"lark"`) || !strings.Contains(string(c.functions[1].Schema), `"input"`) || !strings.Contains(string(c.functions[2].Schema), `"id"`) {
		t.Fatal("lost description, grammar or parameters")
	}
	for i, alias := range []string{"nora_1", "nora_2"} {
		var call struct {
			Type, Name, Arguments string
			ID                    string `json:"call_id"`
		}
		if json.Unmarshal(h[i+1], &call) != nil || call.Name != alias || call.Type != "function_call" {
			t.Fatal("lost history alias", alias)
		}
		event, err := c.resolve(alias, call.ID, json.RawMessage(call.Arguments))
		if err != nil || event.Call == nil || event.Call.Namespace != "functions" || event.Call.Name != []string{"exec", "wait"}[i] || event.Call.Custom != (i == 0) || event.Call.Arguments != []string{"sample", "{}"}[i] {
			t.Fatal("bad round trip", alias, err)
		}
	}
	if _, err := c.resolve("shell", "id", json.RawMessage(`{}`)); err == nil {
		t.Fatal("non-allowlisted name escaped")
	}
	q.Input = append(q.Input, initial)
	if _, _, err := prepare(q); err != turn.ErrInvalid {
		t.Fatal("repeated namespace replaced an existing tool")
	}
}

func TestLunaAlwaysUsesIsolatedAliases(t *testing.T) {
	for _, tc := range []struct{ model, tools string }{
		{"gpt-5.4", lunaNamespace},
		{"gpt-5.6-luna", strings.Replace(lunaNamespace, "functions", "other", 1)},
		{"gpt-5.6-luna", `{"type":"namespace","name":"functions","tools":[{"type":"function","name":"exec"},{"type":"custom","name":"wait"}]}`},
	} {
		c, _, err := prepare(turn.Request{Model: tc.model, Tools: []json.RawMessage{json.RawMessage(tc.tools)}, Input: []json.RawMessage{turn.TextMessage("user", "check")}})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range c.functions {
			if !strings.HasPrefix(f.Name, "nora_") {
				t.Fatal("unexpected alias", f.Name)
			}
		}
	}
}
