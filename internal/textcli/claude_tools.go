package textcli

import (
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// The CLI may emit a complete assistant/user message in addition to (or
// instead of) its partial events. Never search text, thinking or tool payloads.
type claudeMessage struct {
	Content    json.RawMessage
	StopReason string `json:"stop_reason"`
}

func claudeToolBlock(kind string) bool {
	return strings.HasPrefix(kind, "tool_") || strings.HasSuffix(kind, "_tool_use") ||
		strings.HasSuffix(kind, "_tool_result") || kind == "input_json_delta"
}

func (m claudeMessage) checkTools() error {
	if claudeToolBlock(m.StopReason) {
		return turn.ErrToolBlocked
	}
	if len(m.Content) == 0 || m.Content[0] == '"' {
		return nil
	}
	var blocks []struct{ Type string }
	if json.Unmarshal(m.Content, &blocks) != nil {
		return turn.ErrUnavailable
	}
	for _, block := range blocks {
		if claudeToolBlock(block.Type) {
			return turn.ErrToolBlocked
		}
	}
	return nil
}

// In print mode tool failures may be followed by successful text and exit 0.
// Also reject a changed tool inventory before accepting any text. The SDK
// session has its own explicit allowlist and control protocol.
func checkClaudeTools(kind string, line []byte) error {
	if claudeToolBlock(kind) {
		return turn.ErrToolBlocked
	}
	switch kind {
	case "assistant", "user":
		var msg struct {
			Message       claudeMessage
			ToolUseResult json.RawMessage `json:"tool_use_result"`
		}
		if json.Unmarshal(line, &msg) != nil {
			return turn.ErrUnavailable
		}
		if len(msg.ToolUseResult) != 0 && string(msg.ToolUseResult) != "null" {
			return turn.ErrToolBlocked
		}
		return msg.Message.checkTools()
	case "control_request":
		// No SDK host or permission handler exists on the text-only path.
		return turn.ErrToolBlocked
	case "system", "result":
		var msg struct {
			Subtype    string
			Tools      []json.RawMessage
			Servers    []json.RawMessage `json:"mcp_servers"`
			Denied     []json.RawMessage `json:"permission_denials"`
			StopReason string            `json:"stop_reason"`
			ToolUseID  string            `json:"tool_use_id"`
		}
		if json.Unmarshal(line, &msg) != nil {
			return turn.ErrUnavailable
		}
		if len(msg.Tools)+len(msg.Servers)+len(msg.Denied) != 0 || msg.ToolUseID != "" ||
			claudeToolBlock(msg.Subtype) || claudeToolBlock(msg.StopReason) || msg.Subtype == "permission_denied" {
			return turn.ErrToolBlocked
		}
	}
	return nil
}
