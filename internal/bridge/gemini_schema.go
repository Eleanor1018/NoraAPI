package bridge

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Older Gemini clients send OpenAPI Schema with enum-valued types. Only walk
// schema nodes, never property names, examples, defaults or arbitrary arguments.
func geminiParameters(raw json.RawMessage) (json.RawMessage, error) {
	var schema map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&schema) != nil || schema == nil || !geminiSchema(schema, 0) {
		return nil, turn.ErrInvalid
	}
	return json.Marshal(schema)
}

func geminiSchema(node any, depth int) bool {
	schema, ok := node.(map[string]any)
	if !ok || depth > 64 {
		return false
	}
	if kind, exists := schema["type"]; exists {
		name, ok := kind.(string)
		if !ok {
			return false
		}
		name = strings.ToLower(name)
		switch name {
		case "string", "number", "integer", "boolean", "array", "object", "null":
			schema["type"] = name
		default:
			return false
		}
		if schema["nullable"] == true && name != "null" {
			schema["type"] = []string{name, "null"}
			delete(schema, "nullable")
		}
	}
	if items, exists := schema["items"]; exists && !geminiSchema(items, depth+1) {
		return false
	}
	if props, exists := schema["properties"]; exists {
		properties, ok := props.(map[string]any)
		if !ok {
			return false
		}
		for _, child := range properties {
			if !geminiSchema(child, depth+1) {
				return false
			}
		}
	}
	if choices, exists := schema["anyOf"]; exists {
		options, ok := choices.([]any)
		if !ok {
			return false
		}
		for _, child := range options {
			if !geminiSchema(child, depth+1) {
				return false
			}
		}
	}
	return true
}
