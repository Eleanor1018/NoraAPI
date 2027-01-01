package gateway

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Only the newly appended result identifies a continuation. A history may
// also contain older, already completed calls. Protocol decoders and the
// originating CLI still validate the whole request against its checkpoint.
func runnerResult(protocol string, fields map[string]json.RawMessage) string {
	switch protocol {
	case backend.Responses:
		var item struct {
			Type string
			ID   string `json:"call_id"`
		}
		if tailItem(fields["input"], &item) && (item.Type == "function_call_output" || item.Type == "custom_tool_call_output") {
			return item.ID
		}
	case backend.Anthropic:
		var message struct{ Content json.RawMessage }
		var block struct {
			Type string
			ID   string `json:"tool_use_id"`
		}
		if tailItem(fields["messages"], &message) && tailItem(message.Content, &block) && block.Type == "tool_result" {
			return block.ID
		}
	case backend.Gemini:
		var message struct{ Parts json.RawMessage }
		type result struct{ ID string }
		var part struct {
			FunctionResponse *result
			Legacy           *result `json:"function_response"`
		}
		if tailItem(fields["contents"], &message) && tailItem(message.Parts, &part) {
			if part.FunctionResponse != nil {
				return part.FunctionResponse.ID
			}
			if part.Legacy != nil {
				return part.Legacy.ID
			}
		}
	}
	return ""
}

// Keep memory proportional to the largest item, not the number of turns.
func tailItem(raw json.RawMessage, dst any) bool {
	if len(raw) == 0 || raw[0] != '[' {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return false
	}
	var item json.RawMessage
	for dec.More() {
		if dec.Decode(&item) != nil {
			return false
		}
	}
	return json.Unmarshal(item, dst) == nil
}

// Once a tool is called the client can append only complete, ordered pairs.
// Each new Antigravity pair resumes a different suspension of the same job.
// Claude SDK Messages still permits a single handoff.
func nativeResults(protocol string, fields map[string]json.RawMessage) ([]string, bool) {
	var calls []string
	var pending string
	observe := func(kind, id string) bool {
		switch kind {
		case "function_call", "tool_use":
			if pending != "" || id == "" || len(calls) == turn.MaxAgyCalls || slices.Contains(calls, id) {
				return false
			}
			if protocol == backend.Anthropic && len(calls) != 0 {
				return false
			}
			pending = id
		case "function_call_output", "tool_result":
			if pending == "" || pending != id {
				return false
			}
			calls = append(calls, id)
			pending = ""
		case "custom_tool_call", "custom_tool_call_output", "additional_tools":
			return false
		default:
			return pending == "" && len(calls) == 0
		}
		return true
	}
	var valid bool
	switch protocol {
	case backend.Responses:
		type item struct {
			Type string
			ID   string `json:"call_id"`
		}
		valid = visitItems(fields["input"], func(in item) bool {
			return in.Type != "tool_use" && in.Type != "tool_result" && observe(in.Type, in.ID)
		})
	case backend.Anthropic:
		type message struct{ Content json.RawMessage }
		type block struct {
			Type, ID string
			Ref      string `json:"tool_use_id"`
		}
		valid = visitItems(fields["messages"], func(in message) bool {
			if len(in.Content) > 0 && in.Content[0] == '"' {
				return observe("text", "")
			}
			return visitItems(in.Content, func(b block) bool {
				if b.Type == "tool_result" {
					return observe(b.Type, b.Ref)
				}
				return b.Type != "function_call" && b.Type != "function_call_output" && observe(b.Type, b.ID)
			})
		})
	}
	return calls, valid && pending == ""
}

func visitItems[T any](raw json.RawMessage, visit func(T) bool) bool {
	if len(raw) == 0 || raw[0] != '[' {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return false
	}
	for dec.More() {
		var item T
		if dec.Decode(&item) != nil || !visit(item) {
			return false
		}
	}
	return true
}
