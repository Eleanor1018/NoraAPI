package textcli

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// Worker transport already compacts JSON. Most senders use either the
// turn.TextMessage layout or a role/content pair. Keep both byte paths
// allocation-free. An unrecognized shape always keeps its original bytes.
func agyHistoryItem(raw []byte) []byte {
	// Bound optional normalization work on large prompts and replies.
	if len(raw) > 16<<10 {
		return raw
	}
	common := bytes.HasPrefix(raw, []byte(`{"type":"message","role":"`)) ||
		bytes.HasPrefix(raw, []byte(`{"role":"`)) && !bytes.Contains(raw, []byte(`,"type":"message"`))
	if common && !bytes.Contains(raw, []byte(`{"text"`)) && !bytes.Contains(raw, []byte(`\u`)) && !bytes.Contains(raw, []byte(`\/`)) {
		return raw
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return raw
	}
	// Reject repeated names and ambiguous aliases before ordering fields.
	d := json.NewDecoder(bytes.NewReader(raw))
	v, err := argumentValue(d, 0)
	obj, ok := v.(map[string]any)
	if err != nil || !ok {
		return raw
	}
	type part struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	var item struct {
		Type    string `json:"type,omitempty"`
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	if len(obj) == 3 && obj["type"] == "message" {
		item.Type = "message"
	} else if len(obj) != 2 {
		return raw
	}
	item.Role, ok = obj["role"].(string)
	if !ok {
		return raw
	}
	switch content := obj["content"].(type) {
	case string:
		item.Content = content
	case []any:
		parts := make([]part, len(content))
		for i, entry := range content {
			kv, ok := entry.(map[string]any)
			if !ok || len(kv) != 2 {
				return raw
			}
			kind, kindOK := kv["type"].(string)
			text, textOK := kv["text"].(string)
			if !kindOK || !textOK {
				return raw
			}
			parts[i] = part{kind, text}
		}
		item.Content = parts
	default:
		return raw
	}
	canonical, err := json.Marshal(item)
	if err != nil || bytes.ContainsRune(canonical, utf8.RuneError) {
		return raw
	}
	return canonical
}
