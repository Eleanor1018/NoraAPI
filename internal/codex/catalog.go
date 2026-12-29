// Package codex bridges full conversation histories to isolated App Server threads.
package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type object = map[string]any
type tool struct {
	Type        string
	Name        string
	Description string
	Parameters  json.RawMessage
	Format      json.RawMessage
	Tools       []json.RawMessage
}

type name struct{ namespace, local string }
type function struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"inputSchema"`
}
type catalog struct {
	functions      []function
	aliases        map[name]string
	calls          map[string]turn.Call
	ambiguousReply bool
}

// Shorthand messages lose envelope fields when normalized for the CLI.
// Check those fields first, without changing the full-history fallback.
func plainReply(raw json.RawMessage) bool {
	var msg struct {
		Type, ID, Role, Status, Phase string
		Content                       json.RawMessage
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(&msg) == nil && (msg.Status == "" || msg.Status == "completed") &&
		(msg.Phase == "" || msg.Phase == "final_answer")
}

func prepare(req turn.Request) (*catalog, []json.RawMessage, error) {
	c := &catalog{functions: []function{}, aliases: map[name]string{}, calls: map[string]turn.Call{}}
	if err := c.register(req.Model, "", req.Tools); err != nil {
		return nil, nil, err
	}
	history := make([]json.RawMessage, 0, len(req.Input))
	for _, raw := range req.Input {
		var item struct {
			Type, Role, Namespace, Name, Input string
			Content                            json.RawMessage
			Tools                              []json.RawMessage
		}
		if json.Unmarshal(raw, &item) != nil {
			return nil, nil, turn.ErrInvalid
		}
		switch item.Type {
		case "additional_tools":
			if err := c.register(req.Model, "", item.Tools); err != nil {
				return nil, nil, err
			}
			continue
		case "configuration_update":
			// Never apply client-supplied process configuration.
			continue
		case "", "message":
			if item.Role != "user" && item.Role != "developer" && item.Role != "assistant" && item.Role != "system" {
				return nil, nil, turn.ErrInvalid
			}
			if len(item.Content) == 0 {
				return nil, nil, turn.ErrInvalid
			}
			if item.Role == "assistant" && (item.Type == "" || item.Content[0] == '"') && !plainReply(raw) {
				c.ambiguousReply = true
			}
			if item.Content[0] == '"' {
				var text string
				if json.Unmarshal(item.Content, &text) != nil {
					return nil, nil, turn.ErrInvalid
				}
				raw = turn.TextMessage(item.Role, text)
			} else if item.Type == "" {
				raw, _ = json.Marshal(object{"type": "message", "role": item.Role, "content": item.Content})
			}
		case "function_call", "custom_tool_call":
			alias, ok := c.aliases[name{item.Namespace, item.Name}]
			if !ok {
				return nil, nil, turn.ErrInvalid
			}
			var msg map[string]json.RawMessage
			if json.Unmarshal(raw, &msg) != nil {
				return nil, nil, turn.ErrInvalid
			}
			delete(msg, "namespace")
			msg["name"], _ = json.Marshal(alias)
			if item.Type == "custom_tool_call" {
				delete(msg, "input")
				msg["type"] = json.RawMessage(`"function_call"`)
				args, _ := json.Marshal(object{"input": item.Input})
				msg["arguments"], _ = json.Marshal(string(args))
			}
			raw, _ = json.Marshal(msg)
		case "custom_tool_call_output":
			var output map[string]json.RawMessage
			if json.Unmarshal(raw, &output) != nil {
				return nil, nil, turn.ErrInvalid
			}
			output["type"] = json.RawMessage(`"function_call_output"`)
			raw, _ = json.Marshal(output)
		case "function_call_output", "reasoning":
		default:
			return nil, nil, turn.ErrInvalid
		}
		history = append(history, raw)
	}
	if len(history) == 0 {
		return nil, nil, turn.ErrInvalid
	}
	if req.ToolChoice == "none" {
		c.functions = []function{}
		clear(c.calls)
	}
	return c, history, nil
}

// Isolated dynamic tools only accept standalone functions. Keep the reverse
// mapping local to this turn, including for namespaced and free-form calls.
func (c *catalog) register(model, ns string, tools []json.RawMessage) error {
	for _, raw := range tools {
		var t tool
		if json.Unmarshal(raw, &t) != nil {
			return turn.ErrInvalid
		}
		// Auto-advertised hosted search has no local executor. Never expose
		// a backend browser as a tool belonging to the client.
		if t.Type == "web_search" || t.Type == "web_search_preview" {
			continue
		}
		if t.Name == "" || len(t.Name) > 128 {
			return turn.ErrInvalid
		}
		if t.Type == "namespace" && ns == "" {
			if err := c.register(model, t.Name, t.Tools); err != nil {
				return err
			}
			continue
		}
		key := name{ns, t.Name}
		if _, exists := c.aliases[key]; exists {
			return turn.ErrInvalid
		}
		if len(c.functions) >= 256 {
			return turn.ErrInvalid
		}
		alias := "nora_" + strconv.Itoa(len(c.functions))
		// Luna puts isolated functions under "functions" upstream. Keep
		// these two client references aligned with the prompt. Both still
		// use the dynamic RPC; no other tool can claim a non-numbered alias.
		if model == "gpt-5.6-luna" && ns == "functions" &&
			((t.Name == "exec" && t.Type == "custom") || (t.Name == "wait" && t.Type == "function")) {
			alias = t.Name
		}
		qualified := t.Name
		if ns != "" {
			qualified = ns + "." + qualified
		}
		desc := qualified + " — " + t.Description
		switch t.Type {
		case "custom":
			t.Parameters = json.RawMessage(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"],"additionalProperties":false}`)
			desc += "\nPass the raw tool input in the input field. Format: " + string(t.Format)
		case "function":
			if len(t.Parameters) == 0 {
				t.Parameters = json.RawMessage(`{"type":"object","properties":{}}`)
			}
		default:
			return fmt.Errorf("%w: tool kind", turn.ErrInvalid)
		}
		c.functions = append(c.functions, function{"function", alias, desc, t.Parameters})
		c.aliases[key] = alias
		c.calls[alias] = turn.Call{Name: t.Name, Namespace: ns, Custom: t.Type == "custom"}
	}
	return nil
}

func (c *catalog) resolve(alias, id string, args json.RawMessage) (turn.Event, error) {
	call, ok := c.calls[alias]
	if !ok || id == "" || len(args) == 0 {
		return turn.Event{}, turn.ErrUnavailable
	}
	call.ID = id
	call.Arguments = string(args)
	if call.Custom {
		var custom struct{ Input *string }
		if json.Unmarshal(args, &custom) != nil || custom.Input == nil {
			return turn.Event{}, turn.ErrUnavailable
		}
		call.Arguments = *custom.Input
	}
	return turn.Event{Call: &call}, nil
}
