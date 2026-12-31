package textcli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const sdkDeclaration = `{"type":"function","name":"client","description":"Return a test marker","parameters":{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}}`

func TestClaudeSDKToolDeclaration(t *testing.T) {
	valid := json.RawMessage(sdkDeclaration)
	if err := ValidateClaudeSDKTools([]json.RawMessage{valid}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"type":"function","name":"x","parameters":{"type":"array"}}`,
		`{"type":"function","name":"x","parameters":{"type":"object"},"strict":true}`,
		`{"type":"function","name":"x","parameters":{"type":"object"},"command":"Write"}`,
		`{"type":"function","name":"x,Write","parameters":{"type":"object"}}`,
		`{"type":"function","name":"x Bash(*)","parameters":{"type":"object"}}`,
		`{"type":"function","name":"mcp__other__x","parameters":{"type":"object"}}`,
		`{"type":"function","name":"--debug","parameters":{"type":"object"}}`,
		`{"type":"custom","name":"x","parameters":{"type":"object"}}`,
	} {
		if ValidateClaudeSDKTools([]json.RawMessage{json.RawMessage(raw)}) != turn.ErrInvalid {
			t.Fatal("unsafe declaration accepted", raw)
		}
	}
	if ValidateClaudeSDKTools(nil) != turn.ErrInvalid || ValidateClaudeSDKTools([]json.RawMessage{valid, valid}) != turn.ErrInvalid {
		t.Fatal("ambiguous declaration accepted")
	}
}

func TestClaudeSDKMCPControl(t *testing.T) {
	const call = `{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","method":"tools/call","id":2,"params":{"name":"client","arguments":{},"_meta":{"claudecode/toolUseId":"toolu_x"}}}}`
	var out bytes.Buffer
	m := claudeMCP{in: json.NewEncoder(&out), tool: claudeSDKTool{Name: "client"}}
	if m.initialize() != nil {
		t.Fatal("initialize")
	}
	parse := func(data string) claudeControl {
		var c claudeControl
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, bad := range []claudeControl{parse(call), {Subtype: "can_use_tool"}} {
		copy := m
		copy.ids = make(map[string]bool)
		if copy.control("bad", bad) != turn.ErrToolBlocked {
			t.Fatal("early call")
		}
	}
	for id, raw := range []string{
		`{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","method":"initialize","id":0,"params":{"protocolVersion":"2025-11-25"}}}`,
		`{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","method":"notifications/initialized"}}`,
		`{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","method":"tools/list","id":1}}`,
		call,
	} {
		if err := m.control(string(rune('a'+id)), parse(raw)); err != nil {
			t.Fatal(id, err)
		}
	}
	if m.call == nil || m.call.ID != "toolu_x" || m.call.Arguments != "{}" || bytes.Count(out.Bytes(), []byte("\n")) != 4 {
		t.Fatal("missing call or replied before exchange")
	}
	if m.control("d", parse(call)) != turn.ErrToolBlocked || m.control("e", parse(call)) != turn.ErrToolBlocked {
		t.Fatal("accepted repeated call")
	}
}
