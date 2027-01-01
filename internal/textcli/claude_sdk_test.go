package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Control requests can be interleaved with the partial messages, including
// before message_stop. The synthetic transcript keeps these IDs distinct.
const sdkToolTurn = `{"type":"control_response","response":{"subtype":"success","request_id":"nora-init"}}
{"type":"control_request","request_id":"a","request":{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}}}
{"type":"control_request","request_id":"b","request":{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","method":"notifications/initialized"}}}
{"type":"control_request","request_id":"c","request":{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","id":1,"method":"tools/list"}}}
{"type":"system","subtype":"init","model":"model","claude_code_version":"2.1.309","session_id":"s","permissionMode":"dontAsk","tools":["mcp__nora__client"],"mcp_servers":[{"name":"nora","source":"sdk","status":"connected"}]}
{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"message_start","message":{"role":"assistant","id":"m","model":"model","content":[]}}}
{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_x","name":"mcp__nora__client","input":{}}}}
{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"value\": \"sample\"}"}}}
{"type":"assistant","session_id":"s","message":{"role":"assistant","id":"m","model":"model","content":[{"type":"tool_use","id":"toolu_x","name":"mcp__nora__client","input":{"value":"sample"}}]}}
{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"content_block_stop","index":0}}
{"type":"control_request","request_id":"d","request":{"subtype":"mcp_message","server_name":"nora","message":{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"client","arguments":{"value":"sample"},"_meta":{"claudecode/toolUseId":"toolu_x"}}}}}
{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"message_delta","delta":{"stop_reason":"tool_use"}}}
{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"message_stop"}}
`

const sdkAfterHandoff = `{"type":"user","session_id":"s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_x","content":[{"type":"text","text":"fixture-result"}]}]}}
{"type":"stream_event","session_id":"s","api_message_id":"n","event":{"type":"message_start","message":{"role":"assistant","id":"n","model":"model","content":[]}}}
{"type":"stream_event","session_id":"s","api_message_id":"n","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}
{"type":"stream_event","session_id":"s","api_message_id":"n","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}}
{"type":"assistant","session_id":"s","message":{"role":"assistant","id":"n","model":"model","content":[{"type":"text","text":"ok"}]}}
{"type":"stream_event","session_id":"s","api_message_id":"n","event":{"type":"content_block_stop","index":0}}
{"type":"stream_event","session_id":"s","api_message_id":"n","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"}}}
{"type":"stream_event","session_id":"s","api_message_id":"n","event":{"type":"message_stop"}}
{"type":"result","session_id":"s","subtype":"success","is_error":false,"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":4}}
`

func TestClaudeSDKTranscript(t *testing.T) {
	const full = sdkToolTurn + sdkAfterHandoff
	change := func(old, new string) string {
		if !strings.Contains(full, old) {
			t.Fatal("invalid mutation", old)
		}
		return strings.Replace(full, old, new, 1)
	}
	for _, tc := range []struct {
		name, body string
		calls      int
		want       error
	}{
		{"success", full, 1, nil},
		{"no message stop", strings.TrimSuffix(sdkToolTurn, `{"type":"stream_event","session_id":"s","api_message_id":"m","event":{"type":"message_stop"}}`+"\n"), 0, turn.ErrUnavailable},
		{"version drift", change("2.1.309", "2.1.310"), 0, turn.ErrUnavailable},
		{"session changed", change(`"session_id":"s"`, `"session_id":"fork"`), 0, turn.ErrUnavailable},
		{"untrusted server", change(`"source":"sdk"`, `"source":"local"`), 0, turn.ErrToolBlocked},
		{"extra builtin", change(`"tools":["mcp`, `"tools":["Write","mcp`), 0, turn.ErrToolBlocked},
		{"modified mode", change("dontAsk", "manual"), 0, turn.ErrToolBlocked},
		{"changed RPC ID", change(`"id":2`, `"id":8`), 0, turn.ErrToolBlocked},
		{"duplicate control ID", change(`"request_id":"d"`, `"request_id":"c"`), 0, turn.ErrToolBlocked},
		{"permission prompt", change("mcp_message", "can_use_tool"), 0, turn.ErrToolBlocked},
		{"missing original ID", change("claudecode/toolUseId", "wrong"), 0, turn.ErrToolBlocked},
		{"wrong original ID", change(`"claudecode/toolUseId":"toolu_x"`, `"claudecode/toolUseId":"toolu_y"`), 0, turn.ErrToolBlocked},
		{"changed name", change(`"name":"client"`, `"name":"Write"`), 0, turn.ErrToolBlocked},
		{"changed args", change(`"arguments":{"value":"sample"}`, `"arguments":{"value":"other"}`), 0, turn.ErrToolBlocked},
		{"truncated args", change(`sample\"}`, `sample\"`), 0, turn.ErrToolBlocked},
		{"wrong block", change(`"index":0`, `"index":1`), 0, turn.ErrToolBlocked},
		{"unrelated end", change(`"stop_reason":"tool_use"`, `"stop_reason":"end_turn"`), 0, turn.ErrToolBlocked},
		{"wrong result ID", change(`"tool_use_id":"toolu_x"`, `"tool_use_id":"toolu_y"`), 1, turn.ErrToolBlocked},
		{"changed result", change("fixture-result", "redacted"), 1, turn.ErrToolBlocked},
		{"failed result", change(`"type":"tool_result"`, `"type":"tool_result","is_error":true`), 1, turn.ErrToolBlocked},
		{"unexpected EOF", sdkToolTurn, 1, turn.ErrUnavailable},
		{"bad terminal", change(`"is_error":false`, `"is_error":true`), 1, turn.ErrUnavailable},
		{"length cutoff", change("end_turn", "max_tokens"), 1, turn.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool, err := clientToolDeclaration([]json.RawMessage{json.RawMessage(sdkDeclaration)})
			if err != nil {
				t.Fatal(err)
			}
			var in bytes.Buffer
			calls, usage := 0, 0
			var text string
			h := claudeSDK{
				mcp: claudeMCP{in: json.NewEncoder(&in), tool: tool}, model: "model",
				observe: func(line []byte) error { return claudeSignal(line, nil) },
				emit: func(e turn.Event) error {
					if e.Call != nil {
						t.Fatal("unvalidated call emitted")
					}
					text += e.Delta
					if e.Usage != nil {
						usage++
					}
					return nil
				},
				exchange: func(c turn.Call) (string, error) {
					calls++
					if c != (turn.Call{Name: "client", ID: "toolu_x", Arguments: `{"value":"sample"}`}) {
						t.Fatal("bad call")
					}
					return "fixture-result", nil
				},
			}
			err = h.read(t.Context(), strings.NewReader(tc.body), []byte("{}"), func() {})
			if err != tc.want || calls != tc.calls || strings.Count(in.String(), "fixture-result") != calls {
				t.Fatalf("unexpected result: err=%v calls=%d", err, calls)
			}
			if err == nil && (!h.done || text != "ok" || usage != 1 || !strings.Contains(in.String(), `"request_id":"d"`)) {
				t.Fatal("incomplete result")
			}
		})
	}
}

func TestClaudeSDKAbortedExchange(t *testing.T) {
	for _, mode := range []string{"canceled", "denied", "too long", "empty"} {
		t.Run(mode, func(t *testing.T) {
			var in bytes.Buffer
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			call := &turn.Call{Name: "client", ID: "toolu_x", Arguments: "{}"}
			h := claudeSDK{mcp: claudeMCP{call: call, in: json.NewEncoder(&in)}, stream: claudeSDKStream{call: call}}
			h.exchange = func(turn.Call) (string, error) {
				switch mode {
				case "canceled":
					cancel()
					return "never", nil
				case "denied":
					return "", errors.New("client denied")
				case "too long":
					return strings.Repeat("x", ClaudeSDKMaxOutput+1), nil
				default:
					return "", nil
				}
			}
			if err := h.handoff(ctx); err == nil || in.Len() != 0 || h.replied {
				t.Fatal("aborted handoff returned to CLI")
			}
		})
	}
}
