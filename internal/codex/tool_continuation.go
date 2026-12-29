package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// A tool request stays unanswered only while the caller is executing it.
// Keep fingerprints of the client-facing call and the exact original input,
// never the prompt, arguments or output. The RPC ID belongs to the CLI, not
// the client. Only the Runner can use it to answer the pending request.
type pendingTool struct {
	scope, thread, turnID string
	offer                 *toolOffer
	used                  map[[sha256.Size]byte]bool
	rpcID                 int64
	items                 int
	prefix, call          [sha256.Size]byte
}

func toolDigest(call turn.Call) [sha256.Size]byte {
	raw, _ := json.Marshal(call)
	return sha256.Sum256(raw)
}

func (p *pendingTool) matches(req turn.Request, c *catalog) ([]string, bool) {
	if !validScope(req.Scope) || p.scope != req.Scope || len(req.Input) != p.items+2 ||
		fingerprint(req, c, req.Input[:p.items]) != p.prefix {
		return nil, false
	}
	// Only a completed function plus one plain text result is lossless here.
	// CLI transport IDs and timestamps are regenerated at the client.
	var call struct {
		Type, Name, Namespace, ID, Status string
		Arguments, Input                  json.RawMessage
		CallID                            string          `json:"call_id"`
		Metadata                          json.RawMessage `json:"internal_chat_message_metadata_passthrough"`
	}
	var result struct {
		Type, ID, Status string
		CallID           string `json:"call_id"`
		Output           json.RawMessage
		Metadata         json.RawMessage `json:"internal_chat_message_metadata_passthrough"`
	}
	if !toolItem(req.Input[p.items], &call) || (call.Status != "" && call.Status != "completed") ||
		!toolItem(req.Input[p.items+1], &result) || result.Type != call.Type+"_output" ||
		(result.Status != "" && result.Status != "completed") || result.CallID != call.CallID {
		return nil, false
	}
	// Bind kind, original namespace, and exact client-facing input. The
	// internal dynamic tool alias and wrapper must never be echoed here.
	candidate := turn.Call{ID: call.CallID, Namespace: call.Namespace, Name: call.Name}
	var input json.RawMessage
	switch {
	case call.Type == "function_call" && call.Input == nil:
		input = call.Arguments
	case call.Type == "custom_tool_call" && call.Arguments == nil:
		input = call.Input
		candidate.Custom = true
	}
	if len(input) == 0 || input[0] != '"' || json.Unmarshal(input, &candidate.Arguments) != nil || toolDigest(candidate) != p.call {
		return nil, false
	}
	return toolTexts(result.Output)
}

// Codex can return several text blocks. Keep their order and boundaries,
// and reject the entire continuation if any block cannot be represented.
func toolTexts(raw json.RawMessage) ([]string, bool) {
	if len(raw) > 0 && raw[0] == '"' {
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return nil, false
		}
		return []string{value}, true
	}
	var blocks []struct {
		Type string
		Text *string
	}
	if !toolItem(raw, &blocks) || len(blocks) == 0 {
		return nil, false
	}
	values := make([]string, len(blocks))
	for i, b := range blocks {
		if b.Type != "input_text" || b.Text == nil {
			return nil, false
		}
		values[i] = *b.Text
	}
	return values, true
}

func toolItem(raw json.RawMessage, item any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(item) == nil
}

// Custom calls are exposed to the CLI as a standalone function with
// one input field. Any other field would be lost at the client boundary.
func exactWrapper(call turn.Call, args json.RawMessage) bool {
	if !call.Custom {
		return true
	}
	var wrapper struct{ Input *string }
	return toolItem(args, &wrapper) && wrapper.Input != nil && *wrapper.Input == call.Arguments
}

// A single dynamic call must be the only visible item before the client
// handoff. Unpaired reasoning, visible text or compaction makes it ambiguous.
type toolOffer struct {
	turn, alias string
	id, args    [sha256.Size]byte
}

func (r *turnReceipt) mayWait(turnID, id, alias string, args json.RawMessage, representable bool) bool {
	if r.noHandoff {
		return false
	}
	o := r.offer
	switch {
	case !representable:
		r.block("tool_kind")
	case r.returning != nil || r.seen || r.messageStarted || r.reasoningID != "" || [sha256.Size]byte(r.visible.Sum(nil)) != sha256.Sum256(nil):
		r.block("intermediate")
	case o == nil:
		r.block("tool_missing")
	case o.turn != turnID || o.alias != alias:
		r.block("tool_identity")
	case o.id != sha256.Sum256([]byte(id)):
		r.block("tool_id")
	case o.args != sha256.Sum256(args):
		r.block("tool_args")
	}
	return r.blocked == ""
}

func (r *turnReceipt) repeated(id string) bool {
	return r.used[sha256.Sum256([]byte(id))]
}

// The process lease ceiling also bounds the number of call fingerprints.
func (r *turnReceipt) handoff(rpcID int64, thread string, call turn.Call) *pendingTool {
	if r.used == nil {
		r.used = make(map[[sha256.Size]byte]bool)
	}
	r.used[r.offer.id] = true
	return &pendingTool{rpcID: rpcID, thread: thread, turnID: r.offer.turn, call: toolDigest(call), offer: r.offer, used: r.used}
}

type inputText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// A new handoff or checkpoint requires confirmation of the preceding RPC.
// Match the CLI's typed echo only for this request, never store its text.
type toolReturn struct {
	offer *toolOffer
	parts []inputText
}

func (t *toolReturn) matches(id, tool string, args, content json.RawMessage) bool {
	o := t.offer
	if o == nil || o.id != sha256.Sum256([]byte(id)) || o.alias != tool || o.args != sha256.Sum256(args) {
		return false
	}
	var items []struct {
		Type string
		Text *string
	}
	if !toolItem(content, &items) || len(items) != len(t.parts) || len(items) == 0 {
		return false
	}
	for i, v := range items {
		if v.Type != "inputText" || v.Text == nil || *v.Text != t.parts[i].Text {
			return false
		}
	}
	return true
}

func (s *rpc) resumeTool(output []string, c *catalog, emit turn.Emit) error {
	p := s.pending
	// No turn/start, no history injection and no command execution. The
	// current authorized HTTP request owns the remainder of the CLI turn.
	parts := make([]inputText, len(output))
	for i, text := range output {
		parts[i] = inputText{Type: "inputText", Text: text}
	}
	result := object{"success": true, "contentItems": parts}
	s.beginWait()
	if s.write.Encode(object{"id": p.rpcID, "result": result}) != nil {
		return turn.ErrUnavailable
	}
	if s.receipt != nil {
		s.receipt.returning = &toolReturn{offer: p.offer, parts: parts}
		s.receipt.used = p.used
	}
	s.pending = nil
	return s.stream(p.thread, p.turnID, c, emit)
}
