package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestDecodeAnthropic(t *testing.T) {
	const body = `{
		"model":"client-alias","stream":true,"max_tokens":4096,
		"metadata":{"user_id":"ignored"},"thinking":{"type":"adaptive"},"output_config":{"effort":"low"},
		"system":[{"type":"text","text":"first"},{"type":"text","text":"second","cache_control":{"type":"ephemeral"}}],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}}],
		"tool_choice":{"type":"auto","disable_parallel_tool_use":true},
		"messages":[
			{"role":"user","content":"read file"},
			{"role":"assistant","content":[
				{"type":"thinking","thinking":"ignored","signature":"ignored"},
				{"type":"redacted_thinking","data":"ignored"},
				{"type":"text","text":"looking"},
				{"type":"tool_use","name":"Read","id":"call_1","input":{"path":"a","n":9007199254740993}}]},
			{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"call_1","is_error":true,"content":[{"type":"text","text":"missing"},{"type":"text","text":"a"}]},
				{"type":"text","text":"what happened?"}]}
		]
	}`
	req, stream, err := DecodeAnthropic([]byte(body), "luna")
	if err != nil || !stream || req.Model != "luna" || req.Instructions != "first\nsecond" ||
		req.Effort != "low" || req.ToolChoice != "auto" || len(req.Input) != 5 || len(req.Tools) != 1 {
		t.Fatalf("decode = %+v, stream %t, err %v", req, stream, err)
	}
	var tool struct {
		Type, Name, Description string
		Parameters              json.RawMessage
	}
	if json.Unmarshal(req.Tools[0], &tool) != nil || tool.Type != "function" || tool.Name != "Read" ||
		tool.Description != "Read a file" || !strings.Contains(string(tool.Parameters), `"required":["path"]`) {
		t.Fatalf("tool = %s", req.Tools[0])
	}
	type item struct {
		Type, Role, Content, Name, Arguments, Output string
		CallID                                       string `json:"call_id"`
	}
	want := []item{
		{Type: "message", Role: "user", Content: "read file"},
		{Type: "message", Role: "assistant", Content: "looking"},
		{Type: "function_call", Name: "Read", CallID: "call_1", Arguments: `{"path":"a","n":9007199254740993}`},
		{Type: "function_call_output", CallID: "call_1", Output: "Tool error: missing\na"},
		{Type: "message", Role: "user", Content: "what happened?"},
	}
	for i, raw := range req.Input {
		var got item
		if json.Unmarshal(raw, &got) != nil || got != want[i] {
			t.Fatalf("item %d = %s", i, raw)
		}
	}
}

func TestDecodeAnthropicRejectsLossyRequests(t *testing.T) {
	const user = `{"role":"user","content":"hi"}`
	const call = `{"role":"assistant","content":[{"type":"tool_use","id":"1","name":"f","input":{}}]}`
	const result = `{"role":"user","content":[{"type":"tool_result","tool_use_id":"1","content":"ok"}]}`
	for _, messages := range []string{
		"", `{"role":"system","content":"no"}`, `{"role":"assistant","content":"prefill"}`,
		`{"role":"user","content":[{"type":"image"}]}`, `{"role":"user","content":[{"type":"thinking"}]}`,
		`{"role":"user","content":[{"type":"text"}]}`, `{"role":"user","content":[{"type":"tool_use","name":"f","id":"1","input":{}}]}`,
		`{"role":"assistant","content":[{"type":"server_tool_use"}]},` + user,
		result, call + "," + user, call + "," + result + "," + result, call + "," + result + "," + call + "," + result,
		call + "," + strings.Replace(result, `"1"`, `"other"`, 1),
		call + "," + strings.Replace(result, `"ok"`, `[{"type":"image"}]`, 1),
		strings.Replace(call, `"input":{}`, `"input":[]`, 1) + "," + result,
	} {
		if _, _, err := DecodeAnthropic([]byte(`{"messages":[`+messages+`]}`), "luna"); err != turn.ErrInvalid {
			t.Errorf("accepted messages %s", messages)
		}
	}
	for _, options := range []string{
		`"system":[{"type":"image"}]`, `"tools":[{"type":"web_search_20250305","name":"web_search"}]`,
		`"tools":[{"name":"f","input_schema":{"type":"array"}}]`,
		`"tool_choice":{"type":"any"}`, `"tool_choice":{"type":"tool","name":"f"}`,
		`"max_tokens":-1`, `"output_config":{"format":{"type":"json_schema"}}`,
		`"mcp_servers":[{}]`, `"container":"container_1"`, `"stop_sequences":["x"]`,
	} {
		if _, _, err := DecodeAnthropic([]byte(`{"messages":[`+user+`],`+options+`}`), "luna"); err != turn.ErrInvalid {
			t.Errorf("accepted options %s", options)
		}
	}
}
