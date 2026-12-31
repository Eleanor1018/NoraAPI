package textcli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const (
	claudeSDKVersion = "2.1.309"
	claudeMCPVersion = "2025-11-25"
	claudeSDKHost    = "nora"
	// Keep the entire reply inline so the CLI need not persist a large result.
	ClaudeSDKMaxOutput = 8192
)

var sdkCallID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var sdkToolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,47}$`)

type claudeSDKTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"inputSchema"`
}

func (t claudeSDKTool) wireName() string { return "mcp__" + claudeSDKHost + "__" + t.Name }

// ValidateClaudeSDKTools limits this opt-in bridge to one ordinary function.
// Never accept a permission expression, server config or executable here.
func ValidateClaudeSDKTools(tools []json.RawMessage) error {
	_, err := claudeSDKDeclaration(tools)
	return err
}

func claudeSDKDeclaration(tools []json.RawMessage) (claudeSDKTool, error) {
	if len(tools) != 1 || len(tools[0]) > 64<<10 || !json.Valid(tools[0]) {
		return claudeSDKTool{}, turn.ErrInvalid
	}
	var f struct {
		Type, Name, Description string
		Parameters              json.RawMessage
		Strict                  bool
	}
	dec := json.NewDecoder(bytes.NewReader(tools[0]))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || f.Type != "function" || f.Strict ||
		!sdkToolName.MatchString(f.Name) || strings.Contains(f.Name, "__") {
		return claudeSDKTool{}, turn.ErrInvalid
	}
	var schema struct {
		Type       string
		Properties map[string]json.RawMessage
	}
	if json.Unmarshal(f.Parameters, &schema) != nil || schema.Type != "object" {
		return claudeSDKTool{}, turn.ErrInvalid
	}
	return claudeSDKTool{f.Name, f.Description, f.Parameters}, nil
}

// The SDK transports MCP over stdin/stdout. No socket, subprocess, user
// command or external server is registered by the Runner.
type claudeControl struct {
	Subtype string
	Server  string `json:"server_name"`
	Message struct {
		JSONRPC, Method string
		ID              *int
		Params          struct {
			ProtocolVersion, Name string
			Arguments             json.RawMessage
			Meta                  struct {
				ToolID string `json:"claudecode/toolUseId"`
			} `json:"_meta"`
		}
	}
}

type claudeMCP struct {
	in          *json.Encoder
	tool        claudeSDKTool
	ids         map[string]bool
	call        *turn.Call
	callRequest string
}

func (m *claudeMCP) write(v any) error {
	if m.in.Encode(v) != nil {
		return turn.ErrUnavailable
	}
	return nil
}

func (m *claudeMCP) initialize() error {
	m.ids = make(map[string]bool)
	return m.write(map[string]any{
		"type": "control_request", "request_id": "nora-init",
		"request": map[string]any{"subtype": "initialize", "sdkMcpServers": []string{claudeSDKHost}},
	})
}

// Only the exact initialization sequence of the pinned CLI is supported.
// The MCP request ID and the CLI control ID are separate from tool_use_id.
func (m *claudeMCP) control(id string, req claudeControl) error {
	rpc := req.Message
	if id == "" || id == "nora-init" || m.ids[id] || req.Subtype != "mcp_message" || req.Server != claudeSDKHost || rpc.JSONRPC != "2.0" {
		return turn.ErrToolBlocked
	}
	m.ids[id] = true
	switch len(m.ids) {
	case 1:
		if rpc.Method != "initialize" || rpc.ID == nil || *rpc.ID != 0 || rpc.Params.ProtocolVersion != claudeMCPVersion {
			return turn.ErrToolBlocked
		}
		return m.respond(id, *rpc.ID, map[string]any{
			"protocolVersion": claudeMCPVersion,
			"capabilities":    map[string]any{"tools": struct{}{}},
			"serverInfo":      map[string]string{"name": claudeSDKHost, "version": "1.0"},
		})
	case 2:
		if rpc.Method != "notifications/initialized" || rpc.ID != nil {
			return turn.ErrToolBlocked
		}
		return m.respond(id, 0, nil)
	case 3:
		if rpc.Method != "tools/list" || rpc.ID == nil || *rpc.ID != 1 {
			return turn.ErrToolBlocked
		}
		return m.respond(id, *rpc.ID, map[string]any{"tools": []claudeSDKTool{m.tool}})
	case 4:
		if rpc.Method != "tools/call" || rpc.ID == nil || *rpc.ID != 2 || rpc.Params.Name != m.tool.Name ||
			!sdkCallID.MatchString(rpc.Params.Meta.ToolID) || len(rpc.Params.Arguments) == 0 || rpc.Params.Arguments[0] != '{' {
			return turn.ErrToolBlocked
		}
		m.call = &turn.Call{ID: rpc.Params.Meta.ToolID, Name: m.tool.Name, Arguments: string(rpc.Params.Arguments)}
		m.callRequest = id // Hold the response until the entire Claude message has closed.
		return nil
	default:
		return turn.ErrToolBlocked
	}
}

func (m *claudeMCP) respond(id string, rpcID int, result any) error {
	body := map[string]any{}
	if result != nil {
		body["mcp_response"] = map[string]any{"jsonrpc": "2.0", "id": rpcID, "result": result}
	}
	return m.write(map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "success", "request_id": id, "response": body},
	})
}
