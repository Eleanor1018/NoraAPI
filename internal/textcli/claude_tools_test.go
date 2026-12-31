package textcli

import (
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestClaudeToolEnvelopes(t *testing.T) {
	for _, tc := range []struct {
		kind, raw string
		want      error
	}{
		{"assistant", `{"message":{"content":[{"type":"text"},{"type":"tool_use","name":"Write"}]}}`, turn.ErrToolBlocked},
		{"assistant", `{"message":{"content":[{"type":"server_tool_use"}]}}`, turn.ErrToolBlocked},
		{"assistant", `{"message":{"content":[{"type":"mcp_tool_use"}]}}`, turn.ErrToolBlocked},
		{"assistant", `{"message":{"content":[{"type":"web_search_tool_result"}]}}`, turn.ErrToolBlocked},
		{"assistant", `{"message":{"stop_reason":"tool_use"}}`, turn.ErrToolBlocked},
		{"user", `{"message":{"content":[{"type":"tool_result","is_error":true}]}}`, turn.ErrToolBlocked},
		{"user", `{"tool_use_result":{}}`, turn.ErrToolBlocked},
		{"tool_progress", `{}`, turn.ErrToolBlocked},
		{"tool_use_summary", `{}`, turn.ErrToolBlocked},
		{"system", `{"subtype":"init","tools":["Write"]}`, turn.ErrToolBlocked},
		{"system", `{"subtype":"init","mcp_servers":[{}]}`, turn.ErrToolBlocked},
		{"system", `{"subtype":"permission_denied"}`, turn.ErrToolBlocked},
		{"control_request", `{"request":{"subtype":"mcp_message"}}`, turn.ErrToolBlocked},
		{"result", `{"subtype":"success","permission_denials":[{}]}`, turn.ErrToolBlocked},
		{"result", `{"stop_reason":"tool_use"}`, turn.ErrToolBlocked},
		{"assistant", `{"message":{"content":{"type":"text"}}}`, turn.ErrUnavailable},
		{"user", `{"message":{"content":"tool_result"}}`, nil},
		{"assistant", `{"message":{"content":[{"type":"text","text":"{\"type\":\"tool_use\"}"},{"type":"thinking"}]}}`, nil},
		{"system", `{"subtype":"init","tools":[],"mcp_servers":[]}`, nil},
		{"result", `{"result":"tool_use","stop_reason":"end_turn","permission_denials":[]}`, nil},
	} {
		if got := checkClaudeTools(tc.kind, []byte(tc.raw)); got != tc.want {
			t.Errorf("%s %s: got %v, want %v", tc.kind, tc.raw, got, tc.want)
		}
	}
}
