package bridge

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Text CLIs cannot round-trip tools or reasoning. Decode a closed subset of
// each wire format before any lossy transformations in the Codex decoders.
// As with Responses, the CLI owns output limits.
func DecodeAnthropicText(body []byte, model string) (turn.Request, bool, error) {
	var in struct {
		Model     string
		Stream    bool
		MaxTokens *int64 `json:"max_tokens"`
		System    json.RawMessage
		Messages  []struct {
			Role    string
			Content json.RawMessage
		}
	}
	if !strictJSON(body, &in) || in.MaxTokens != nil && *in.MaxTokens <= 0 ||
		len(in.Messages) == 0 || in.Messages[len(in.Messages)-1].Role != "user" {
		return turn.Request{}, false, turn.ErrInvalid
	}
	req := turn.Request{Model: model}
	if len(in.System) != 0 {
		text, ok := messageText(in.System)
		if !ok {
			return turn.Request{}, false, turn.ErrInvalid
		}
		req.Instructions = text
	}
	for _, m := range in.Messages {
		text, ok := messageText(m.Content)
		if !ok || m.Role != "user" && m.Role != "assistant" {
			return turn.Request{}, false, turn.ErrInvalid
		}
		req.Input = append(req.Input, turn.TextMessage(m.Role, text))
	}
	return req, in.Stream, nil
}

func strictJSON(body []byte, dst any) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return json.Valid(body) && dec.Decode(dst) == nil
}

func messageText(raw json.RawMessage) (string, bool) {
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return "", false
		}
		return text, text != ""
	}
	var blocks []struct{ Type, Text string }
	if !strictJSON(raw, &blocks) || len(blocks) == 0 {
		return "", false
	}
	lines := make([]string, len(blocks))
	for i, block := range blocks {
		if block.Type != "text" || block.Text == "" {
			return "", false
		}
		lines[i] = block.Text
	}
	return strings.Join(lines, "\n"), true
}

type textContent struct {
	Role  string
	Parts []struct{ Text string }
}

func (c textContent) text() (string, bool) {
	lines := make([]string, len(c.Parts))
	for i, part := range c.Parts {
		if part.Text == "" {
			return "", false
		}
		lines[i] = part.Text
	}
	return strings.Join(lines, "\n"), len(lines) > 0
}

// DecodeGeminiText preserves each content's role and groups its text parts
// into one transcript message, including when a client uses ProtoJSON names.
func DecodeGeminiText(body []byte, model string) (turn.Request, error) {
	var in struct {
		SystemInstruction *textContent
		Contents          []textContent
		GenerationConfig  geminiTextConfig
	}
	if !decodeGeminiJSON(body, &in) || !in.GenerationConfig.valid() ||
		len(in.Contents) == 0 || in.Contents[len(in.Contents)-1].Role == "model" {
		return turn.Request{}, turn.ErrInvalid
	}
	req := turn.Request{Model: model}
	if sys := in.SystemInstruction; sys != nil {
		text, ok := sys.text()
		if !ok || sys.Role != "" && sys.Role != "user" && sys.Role != "system" {
			return turn.Request{}, turn.ErrInvalid
		}
		req.Instructions = text
	}
	for _, m := range in.Contents {
		role := "user"
		switch m.Role {
		case "", "user":
		case "model":
			role = "assistant"
		default:
			return turn.Request{}, turn.ErrInvalid
		}
		text, ok := m.text()
		if !ok {
			return turn.Request{}, turn.ErrInvalid
		}
		req.Input = append(req.Input, turn.TextMessage(role, text))
	}
	return req, nil
}
