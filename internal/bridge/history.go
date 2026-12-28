package bridge

import (
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// History builds the input items consumed by the Codex tool catalog.
// A result can only reference a previously declared, unresolved call.
type History struct {
	Items []json.RawMessage
	calls map[string]string
}

func (h *History) add(fields map[string]any) error {
	data, err := json.Marshal(fields)
	if err != nil {
		return turn.ErrInvalid
	}
	h.Items = append(h.Items, data)
	return nil
}

func (h *History) Text(role, text string) error {
	if role != "user" && role != "assistant" && role != "developer" {
		return turn.ErrInvalid
	}
	return h.add(map[string]any{"type": "message", "role": role, "content": text})
}

func object(data json.RawMessage) bool {
	s := strings.TrimSpace(string(data))
	return len(s) > 0 && s[0] == '{' && json.Valid(data)
}

func (h *History) Call(id, name string, args json.RawMessage) error {
	if h.calls == nil {
		h.calls = make(map[string]string)
	}
	if _, used := h.calls[id]; used || strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" || !object(args) {
		return turn.ErrInvalid
	}
	h.calls[id] = name
	return h.add(map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(args)})
}

// Name may be empty when the client identifies the call by ID alone.
func (h *History) Result(id, name, output string) error {
	pending := h.calls[id]
	if pending == "" || (name != "" && name != pending) {
		return turn.ErrInvalid
	}
	h.calls[id] = ""
	return h.add(map[string]any{"type": "function_call_output", "call_id": id, "output": output})
}

func (h *History) Complete() bool {
	for _, name := range h.calls {
		if name != "" {
			return false
		}
	}
	return len(h.Items) > 0
}

func AddTool(req *turn.Request, name, description string, schema json.RawMessage) error {
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	if strings.TrimSpace(name) == "" || len(name) > 128 || !object(schema) || len(req.Tools) >= 256 {
		return turn.ErrInvalid
	}
	data, err := json.Marshal(map[string]any{"type": "function", "name": name, "description": description, "parameters": schema})
	if err != nil {
		return turn.ErrInvalid
	}
	req.Tools = append(req.Tools, data)
	return nil
}
