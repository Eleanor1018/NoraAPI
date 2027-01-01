package textcli

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const preToolEvent = `{"hookEventName":"PreToolUse","stepIdx":2,"conversationId":"c","rootConversationId":"c","toolCall":{"id":"orig-id","name":"call_mcp_tool","args":{"ServerName":"nora","ToolName":"run_tests","Arguments":{}}}}`
const toolRPC = `{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"run_tests","arguments":{},"_meta":{"antigravity.google/conversation_id":"c"}}}`

func TestAgyMCPLocalBinding(t *testing.T) {
	var calls int
	fixture := func() *agyMCP {
		return &agyMCP{host: "127.0.0.1:1234", token: "test", tools: []clientTool{{Name: "run_tests"}}, exchange: func(c turn.Call) (string, error) {
			if c.ID != "orig-id" || c.Arguments != "{}" || c.Name != "run_tests" {
				t.Fatal("wrong external call")
			}
			calls++
			return "client receipt", nil
		}}
	}
	post := func(m *agyMCP, raw, token, origin string) int {
		req := httptest.NewRequest("POST", "http://127.0.0.1:1234/mcp", strings.NewReader(raw))
		req.Header.Set("X-Nora-Session", token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, change := range [][2]string{{"nora", "other"}, {"run_tests", "other"}, {"call_mcp_tool", "read_file"}, {"orig-id", ""}, {"rootConversationId", "absent"}, {"PreToolUse", "PostToolUse"}} {
		m := fixture()
		if m.authorize([]byte(strings.Replace(preToolEvent, change[0], change[1], 1))) || m.validEnd(false) {
			t.Fatalf("allowed %s", change[0])
		}
	}
	for _, raw := range []string{strings.Replace(toolRPC, "run_tests", "other", 1), strings.Replace(toolRPC, `"c"`, `"b"`, 1), strings.Replace(toolRPC, "{}", `{"a":2}`, 1), strings.Replace(toolRPC, "{}", `{"a":2,"a":1}`, 1)} {
		m := fixture()
		if !m.authorize([]byte(preToolEvent)) || post(m, raw, "test", "") != 400 {
			t.Fatal("unbound request accepted")
		}
	}
	m := fixture()
	if post(m, toolRPC, "test", "") != 400 || m.authorize([]byte(preToolEvent)) {
		t.Fatal("RPC without a hook")
	}
	m = fixture()
	if !m.authorize([]byte(preToolEvent)) || m.authorize([]byte(preToolEvent)) {
		t.Fatal("duplicate pre-hook accepted")
	}
	m = fixture()
	if !m.authorize([]byte(preToolEvent)) || post(m, toolRPC, "invalid", "") != 401 || post(m, toolRPC, "test", "http://localhost") != 403 || calls != 0 {
		t.Fatal("unauthorized request reached client")
	}
	if post(m, toolRPC, "test", "") != 200 || calls != 1 {
		t.Fatal("missing handoff")
	}
	args := agyArguments{ServerName: "nora", ToolName: "run_tests"}
	if m.confirm("c", 2, args, "wrong") || m.confirm("c", 3, args, "client receipt") || !m.confirm("c", 2, args, "client receipt") || !m.validEnd(true) || m.validEnd(false) {
		t.Fatal("unverified receipt")
	}
	if post(m, toolRPC, "test", "") != 400 || calls != 1 || m.validEnd(true) {
		t.Fatal("replay accepted")
	}
}

func TestAgyMCPNoImplicitGrant(t *testing.T) {
	r := Runner{Provider: "antigravity", Home: "/unavailable", Account: "owner"}
	q := turn.Request{Scope: strings.Repeat("a", 64), Model: "gemini-test", Input: []json.RawMessage{turn.TextMessage("user", "hello")}, Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"run_tests","parameters":{"type":"object"}}`)}}
	emit := func(turn.Event) error { t.Fatal("unexpected event"); return nil }
	if err := r.Run(context.Background(), q, emit); err == nil {
		t.Fatal("default accepted tools")
	}
	r = r.WithAgyMCP()
	defer r.Close()
	q.Input = append(q.Input, json.RawMessage(`{"type":"function_call","name":"run_tests","call_id":"old","arguments":"{}"}`), json.RawMessage(`{"type":"function_call_output","call_id":"old","output":"x"}`))
	if err := r.Run(t.Context(), q, emit); err == nil {
		t.Fatal("accepted orphaned result")
	}
	q.Input = q.Input[:1]
	q.Scope = ""
	if err := r.Run(t.Context(), q, emit); err != turn.ErrInvalid {
		t.Fatal("missing scope accepted")
	}
}
