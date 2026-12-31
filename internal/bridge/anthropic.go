package bridge

import (
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type anthropicRequest struct {
	Model     string
	System    json.RawMessage
	Stream    bool
	MaxTokens *int64 `json:"max_tokens"`
	Messages  []struct {
		Role    string
		Content json.RawMessage
	}
	Tools []struct {
		Type, Name, Description string
		InputSchema             json.RawMessage `json:"input_schema"`
		Strict                  bool
		DeferLoading            bool     `json:"defer_loading"`
		AllowedCallers          []string `json:"allowed_callers"`
	}
	ToolChoice   *struct{ Type string } `json:"tool_choice"`
	Thinking     *struct{ Type string }
	OutputConfig struct {
		Effort string
		Format *json.RawMessage
	} `json:"output_config"`
	OutputFormat  *json.RawMessage  `json:"output_format"`
	StopSequences []string          `json:"stop_sequences"`
	MCPServers    []json.RawMessage `json:"mcp_servers"`
	Container     *json.RawMessage
}

// DecodeAnthropic only maps client tools and text into a stateless CLI turn.
// The router supplies the authorized model. Sampling and token budgets are
// advisory on this path, as the Runner exposes only reasoning effort.
func DecodeAnthropic(body []byte, model string) (turn.Request, bool, error) {
	var in anthropicRequest
	if json.Unmarshal(body, &in) != nil {
		return turn.Request{}, false, turn.ErrInvalid
	}
	req := turn.Request{Model: model}
	if err := in.decode(&req, false); err != nil {
		return turn.Request{}, false, turn.ErrInvalid
	}
	return req, in.Stream, nil
}

// DecodeClaudeSDK keeps the text path closed by default. A denied tool must
// never be acknowledged as successful MCP output by the suspended CLI.
func DecodeClaudeSDK(body []byte, model string) (turn.Request, bool, error) {
	var in anthropicRequest
	if !strictJSON(body, &in) {
		return turn.Request{}, false, turn.ErrInvalid
	}
	if len(in.Tools) == 0 {
		return DecodeAnthropicText(body, model)
	}
	if len(in.Tools) != 1 || in.Thinking != nil || in.OutputConfig.Effort != "" || in.ToolChoice != nil && in.ToolChoice.Type != "auto" {
		return turn.Request{}, false, turn.ErrInvalid
	}
	req := turn.Request{Model: model}
	if err := in.decode(&req, true); err != nil {
		return turn.Request{}, false, err
	}
	return req, in.Stream, nil
}

func (in *anthropicRequest) decode(req *turn.Request, sdk bool) error {
	if (in.MaxTokens != nil && *in.MaxTokens <= 0) || len(in.StopSequences) > 0 ||
		len(in.MCPServers) > 0 || in.Container != nil || in.OutputFormat != nil || in.OutputConfig.Format != nil {
		return turn.ErrInvalid
	}
	if in.ToolChoice != nil {
		switch in.ToolChoice.Type {
		case "auto", "none":
			req.ToolChoice = in.ToolChoice.Type
		default:
			return turn.ErrInvalid
		}
	}
	if in.Thinking != nil {
		switch in.Thinking.Type {
		case "enabled", "disabled", "adaptive":
		default:
			return turn.ErrInvalid
		}
	}
	switch effort := in.OutputConfig.Effort; effort {
	case "", "low", "medium", "high", "xhigh":
		req.Effort = effort
	case "max":
		req.Effort = "xhigh"
	default:
		return turn.ErrInvalid
	}
	for _, tool := range in.Tools {
		var schema struct{ Type string }
		if (tool.Type != "" && tool.Type != "custom") || tool.Strict || tool.DeferLoading ||
			(len(tool.AllowedCallers) > 0 && (len(tool.AllowedCallers) != 1 || tool.AllowedCallers[0] != "direct")) ||
			json.Unmarshal(tool.InputSchema, &schema) != nil || schema.Type != "object" {
			return turn.ErrInvalid
		}
		if err := AddTool(req, tool.Name, tool.Description, tool.InputSchema); err != nil {
			return err
		}
	}
	system, err := anthropicText(in.System)
	if err != nil {
		return err
	}
	req.Instructions = system
	var history History
	pending := 0
	for _, msg := range in.Messages {
		if msg.Role != "user" && msg.Role != "assistant" {
			return turn.ErrInvalid
		}
		blocks, err := anthropicBlocks(msg.Content)
		if err != nil || len(blocks) == 0 {
			return turn.ErrInvalid
		}
		for _, b := range blocks {
			// Results must precede any new user text.
			if msg.Role == "user" && pending > 0 && b.Type != "tool_result" {
				return turn.ErrInvalid
			}
			switch b.Type {
			case "text":
				if b.Text == nil || *b.Text == "" || history.Text(msg.Role, *b.Text) != nil {
					return turn.ErrInvalid
				}
			case "thinking", "redacted_thinking":
				// Provider-specific reasoning and signatures are not chat text.
				if sdk || msg.Role != "assistant" {
					return turn.ErrInvalid
				}
			case "tool_use":
				if msg.Role != "assistant" || (b.Caller != nil && b.Caller.Type != "direct") ||
					history.Call(b.ID, b.Name, b.Input) != nil {
					return turn.ErrInvalid
				}
				pending++
			case "tool_result":
				if msg.Role != "user" || b.Status != "" || (sdk && b.IsError) {
					return turn.ErrInvalid
				}
				result, err := anthropicText(b.Content)
				if err != nil {
					return err
				}
				if b.IsError {
					result = "Tool error: " + result
				}
				if err := history.Result(b.ToolUseID, b.Name, result); err != nil {
					return err
				}
				pending--
			default:
				return turn.ErrInvalid
			}
		}
	}
	// The Runner cannot continue a partial assistant response.
	if !history.Complete() || in.Messages[len(in.Messages)-1].Role != "user" {
		return turn.ErrInvalid
	}
	req.Input = history.Items
	return nil
}

type anthropicBlock struct {
	Type, ID, Name, Status string
	Text                   *string
	Input, Content         json.RawMessage
	Caller                 *struct{ Type string }
	ToolUseID              string `json:"tool_use_id"`
	IsError                bool   `json:"is_error"`
}

func anthropicBlocks(raw json.RawMessage) ([]anthropicBlock, error) {
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return nil, turn.ErrInvalid
		}
		return []anthropicBlock{{Type: "text", Text: &text}}, nil
	}
	var blocks []anthropicBlock
	if json.Unmarshal(raw, &blocks) != nil || blocks == nil {
		return nil, turn.ErrInvalid
	}
	return blocks, nil
}

// System instructions and function results can be a string or text blocks.
// Neither position allows tool invocations, media or reasoning.
func anthropicText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	blocks, err := anthropicBlocks(raw)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for i, b := range blocks {
		if b.Type != "text" || b.Text == nil {
			return "", turn.ErrInvalid
		}
		if i > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(*b.Text)
	}
	return text.String(), nil
}
