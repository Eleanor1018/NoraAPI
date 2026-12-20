package codex

import (
	"encoding/json"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"strings"
	"testing"
)

func TestIsolatedCatalog(t *testing.T) {
	var req turn.Request
	if err := json.Unmarshal([]byte(`{"input":[
  {"type":"additional_tools","tools":[{"type":"namespace","name":"functions","tools":[{"type":"custom","name":"exec"}]}]},
  {"role":"user","content":"hi"},
  {"type":"custom_tool_call","namespace":"functions","name":"exec","call_id":"a","input":"hello"},
  {"type":"custom_tool_call_output","call_id":"a","output":"ok"},
  {"type":"configuration_update","reasoning":{}}
 ]}`), &req); err != nil {
		t.Fatal(err)
	}
	c, h, err := prepare(req)
	if err != nil || len(h) != 3 || len(c.functions) != 1 || !strings.Contains(string(h[1]), "nora_0") || !strings.Contains(string(h[2]), "function_call_output") {
		t.Fatal(h, err)
	}
	event, err := c.resolve("nora_0", "a", json.RawMessage(`{"input":"hello"}`))
	if err != nil || event.Call.Name != "exec" || event.Call.Namespace != "functions" || event.Call.Arguments != "hello" || !event.Call.Custom {
		t.Fatal(event, err)
	}
	if _, err = c.resolve("shell", "b", json.RawMessage(`{}`)); err == nil {
		t.Fatal("accepted unregistered tool")
	}
	req.ToolChoice = "none"
	c, _, err = prepare(req)
	if err != nil || len(c.functions) != 0 || len(c.calls) != 0 {
		t.Fatal("tools not disabled")
	}
}
