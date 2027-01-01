package textcli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

var sdkCallID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var sdkToolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,47}$`)

type clientTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"inputSchema"`
}

func (t clientTool) wireName() string { return "mcp__" + claudeSDKHost + "__" + t.Name }

// ValidateClaudeSDKTools limits this opt-in bridge to one ordinary function.
// Never accept a permission expression, server config or executable here.
func ValidateClaudeSDKTools(tools []json.RawMessage) error {
	_, err := clientToolDeclaration(tools)
	return err
}

func clientToolDeclaration(tools []json.RawMessage) (clientTool, error) {
	if len(tools) != 1 {
		return clientTool{}, turn.ErrInvalid
	}
	return parseClientTool(tools[0])
}

// Native MCP and the Claude SDK accept ordinary function declarations only.
// Validate the complete set before a CLI is started or any name enters policy.
func agyDeclarations(raw []json.RawMessage) ([]clientTool, error) {
	if len(raw) == 0 || len(raw) > turn.MaxAgyTools {
		return nil, turn.ErrInvalid
	}
	tools := make([]clientTool, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		tool, err := parseClientTool(item)
		if err != nil || seen[tool.Name] {
			return nil, turn.ErrInvalid
		}
		seen[tool.Name] = true
		tools = append(tools, tool)
	}
	return tools, nil
}

func parseClientTool(raw json.RawMessage) (clientTool, error) {
	if len(raw) > 64<<10 || !json.Valid(raw) {
		return clientTool{}, turn.ErrInvalid
	}
	var f struct {
		Type, Name, Description string
		Parameters              json.RawMessage
		Strict                  bool
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || f.Type != "function" || f.Strict ||
		!sdkToolName.MatchString(f.Name) || strings.Contains(f.Name, "__") {
		return clientTool{}, turn.ErrInvalid
	}
	var schema struct {
		Type       string
		Properties map[string]json.RawMessage
	}
	if json.Unmarshal(f.Parameters, &schema) != nil || schema.Type != "object" {
		return clientTool{}, turn.ErrInvalid
	}
	return clientTool{f.Name, f.Description, f.Parameters}, nil
}
