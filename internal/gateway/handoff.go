package gateway

import (
	"bytes"
	"encoding/json"

	"github.com/Eleanor1018/NoraAPI/internal/backend"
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
