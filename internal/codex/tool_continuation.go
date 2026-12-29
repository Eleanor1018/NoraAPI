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
	scope, thread string
	rpcID         int64
	items         int
	prefix, call  [sha256.Size]byte
}

func toolDigest(call turn.Call) [sha256.Size]byte {
	raw, _ := json.Marshal(call)
	return sha256.Sum256(raw)
}

func (p *pendingTool) matches(req turn.Request, c *catalog) (string, bool) {
	if req.Scope == "" || p.scope != req.Scope || len(req.Input) != p.items+2 ||
		fingerprint(req, c, req.Input[:p.items]) != p.prefix {
		return "", false
	}
	// Only a completed function plus one plain text result is lossless here.
	// CLI transport IDs and timestamps are regenerated at the client.
	var call struct {
		Type, Name, Namespace, Arguments, ID, Status string
		CallID                                       string          `json:"call_id"`
		Metadata                                     json.RawMessage `json:"internal_chat_message_metadata_passthrough"`
	}
	var result struct {
		Type, ID, Status string
		CallID           string `json:"call_id"`
		Output           *string
		Metadata         json.RawMessage `json:"internal_chat_message_metadata_passthrough"`
	}
	if !toolItem(req.Input[p.items], &call) || call.Type != "function_call" || (call.Status != "" && call.Status != "completed") ||
		p.call != toolDigest(turn.Call{ID: call.CallID, Namespace: call.Namespace, Name: call.Name, Arguments: call.Arguments}) ||
		!toolItem(req.Input[p.items+1], &result) || result.Type != "function_call_output" || (result.Status != "" && result.Status != "completed") ||
		result.CallID != call.CallID || result.Output == nil {
		return "", false
	}
	return *result.Output, true
}

func toolItem(raw json.RawMessage, item any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(item) == nil
}
