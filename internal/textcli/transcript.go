package textcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const maxModelBytes = 128
const transcriptTask = "Reply as the assistant to the conversation in messages, following instructions if provided. Output only the assistant reply text."

func validKey(k string) bool {
	if k == "" {
		return false
	}
	for i := range len(k) {
		if k[i] < 0x21 || k[i] > 0x7e {
			return false
		}
	}
	return true
}

func validModel(m string) bool {
	if len(m) == 0 || len(m) > maxModelBytes || strings.Contains(m, "..") {
		return false
	}
	for i := range len(m) {
		b := m[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			(i > 0 && (b == '.' || b == '_' || b == '-' || b == ':')) {
			continue
		}
		return false
	}
	return true
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func buildTranscript(req turn.Request) ([]byte, error) {
	if !validModel(req.Model) {
		return nil, fmt.Errorf("%w: invalid model", turn.ErrInvalid)
	}
	if len(req.Tools) > 0 {
		return nil, fmt.Errorf("%w: tools are not supported", turn.ErrInvalid)
	}
	if req.ToolChoice != "" && req.ToolChoice != "auto" && req.ToolChoice != "none" {
		return nil, fmt.Errorf("%w: unsupported tool_choice", turn.ErrInvalid)
	}
	if len(req.Input) == 0 {
		return nil, fmt.Errorf("%w: empty input", turn.ErrInvalid)
	}
	msgs := make([]message, 0, len(req.Input))
	for _, raw := range req.Input {
		msg, err := parseInputItem(raw)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, msg)
	}
	return encodeTranscript(transcriptTask, req.Instructions, msgs)
}

func encodeTranscript(task, instructions string, msgs []message) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(struct {
		Task         string    `json:"task,omitempty"`
		Instructions string    `json:"instructions,omitempty"`
		Messages     []message `json:"messages"`
	}{task, instructions, msgs})
	if err != nil {
		return nil, turn.ErrInvalid
	}
	// Both CLIs can expand @file references before tool permission checks.
	return bytes.ReplaceAll(buf.Bytes(), []byte("@"), []byte(`\u0040`)), nil
}

func parseInputItem(raw json.RawMessage) (message, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return message{}, fmt.Errorf("%w: input item must be an object", turn.ErrInvalid)
	}
	var item struct {
		Type, Role string
		Content    json.RawMessage
	}
	if json.Unmarshal(trimmed, &item) != nil {
		return message{}, fmt.Errorf("%w: malformed input item", turn.ErrInvalid)
	}
	switch item.Type {
	case "", "message":
	case "additional_tools", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output":
		return message{}, fmt.Errorf("%w: tools are not supported", turn.ErrInvalid)
	default:
		return message{}, fmt.Errorf("%w: unsupported input item", turn.ErrInvalid)
	}
	switch item.Role {
	case "system", "developer", "user", "assistant":
	default:
		return message{}, fmt.Errorf("%w: unsupported message role", turn.ErrInvalid)
	}
	content := bytes.TrimSpace(item.Content)
	if len(content) == 0 {
		return message{}, fmt.Errorf("%w: missing message content", turn.ErrInvalid)
	}
	if content[0] == '"' {
		var text string
		if json.Unmarshal(content, &text) != nil {
			return message{}, fmt.Errorf("%w: invalid text content", turn.ErrInvalid)
		}
		return message{Role: item.Role, Content: text}, nil
	}
	if content[0] != '[' {
		return message{}, fmt.Errorf("%w: unsupported message content", turn.ErrInvalid)
	}
	var parts []struct {
		Type string
		Text *string
	}
	if json.Unmarshal(content, &parts) != nil || len(parts) == 0 {
		return message{}, fmt.Errorf("%w: invalid content parts", turn.ErrInvalid)
	}
	wantType := "input_text"
	if item.Role == "assistant" {
		wantType = "output_text"
	}
	var sb strings.Builder
	for i, part := range parts {
		if part.Type != wantType || part.Text == nil {
			return message{}, fmt.Errorf("%w: unsupported content part", turn.ErrInvalid)
		}
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(*part.Text)
	}
	return message{Role: item.Role, Content: sb.String()}, nil
}
