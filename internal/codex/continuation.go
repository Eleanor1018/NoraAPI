package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func validScope(scope string) bool {
	if len(scope) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(scope)
	return err == nil
}

// A checkpoint stores no prompt or reply. The CLI owns the ephemeral thread.
// A caller can only append one user turn to an exact, acknowledged transcript.
type checkpoint struct {
	thread   string
	items    int
	prefix   [sha256.Size]byte
	reply    [sha256.Size]byte
	rawItems int // tool handoffs also bind the original client-side envelope
}

func fingerprint(req turn.Request, c *catalog, history []json.RawMessage) [sha256.Size]byte {
	h := sha256.New()
	enc := json.NewEncoder(h)
	// These values have already passed decoding and catalog validation.
	_ = enc.Encode([]string{req.Model, req.Instructions, req.Effort, req.ToolChoice})
	_ = enc.Encode(req.Tools)
	_ = enc.Encode(c.functions)
	for _, raw := range history {
		_, _ = h.Write(raw)
		_, _ = h.Write([]byte{'\n'})
	}
	return [sha256.Size]byte(h.Sum(nil))
}

func (p checkpoint) matches(req turn.Request, c *catalog, history []json.RawMessage) bool {
	if p.thread == "" || len(history) != p.items+2 || c.ambiguousReply {
		return false
	}
	var next struct{ Type, Role string }
	if json.Unmarshal(history[p.items+1], &next) != nil || next.Type != "message" || next.Role != "user" {
		return false
	}
	// The wire protocols assign their own response IDs. Ignore only envelope
	// metadata which carries no extra assistant content.
	var reply struct {
		Type, ID, Role, Status, Phase string
		Content                       []struct {
			Type, Text  string
			Annotations []json.RawMessage
		}
	}
	dec := json.NewDecoder(bytes.NewReader(history[p.items]))
	dec.DisallowUnknownFields()
	if dec.Decode(&reply) != nil || reply.Type != "message" || reply.Role != "assistant" ||
		(reply.Status != "" && reply.Status != "completed") || (reply.Phase != "" && reply.Phase != "final_answer") || len(reply.Content) != 1 {
		return false
	}
	part := reply.Content[0]
	if part.Type != "output_text" || len(part.Annotations) != 0 || sha256.Sum256([]byte(part.Text)) != p.reply {
		return false
	}
	if p.rawItems != 0 {
		return len(req.Input) == p.rawItems+2 && fingerprint(req, c, req.Input[:p.rawItems]) == p.prefix
	}
	return fingerprint(req, c, history[:p.items]) == p.prefix
}

// Only a completed CLI-local reasoning item may precede the visible
// answer or tool. Its content belongs to the ephemeral CLI thread.
type turnReceipt struct {
	noHandoff            bool
	turnID, reasoningID  string
	paired               bool
	visible              hash.Hash
	final                [sha256.Size]byte
	seen, messageStarted bool
	blocked              string
	offer                *toolOffer
	returning            *toolReturn
	used                 map[[sha256.Size]byte]bool
}

// Keep only the first reason. Never store event payloads or vendor strings.
func (r *turnReceipt) block(reason string) {
	if r.blocked == "" {
		r.blocked = reason
	}
}

type itemEvent struct {
	ThreadID, TurnID string
	Item             struct {
		Type, Phase, Tool, ID, Status, Namespace string
		Text                                     *string
		Arguments, ContentItems                  json.RawMessage
		Success                                  bool
	}
}

// Decode each lifecycle event once. Only items belonging to this turn can
// supply a timing sample or participate in final-message validation.
func (r *turnReceipt) observe(thread string, raw json.RawMessage, completed bool) (item itemEvent) {
	if json.Unmarshal(raw, &item) != nil || item.ThreadID != thread ||
		(r.turnID != "" && r.turnID != item.TurnID) || r.offer != nil {
		r.block("unknown")
		return itemEvent{}
	}
	if t := r.returning; t != nil {
		x := item.Item
		if !completed || x.Type != "dynamicToolCall" || x.Status != "completed" || !x.Success || x.Namespace != "" ||
			!t.matches(x.ID, x.Tool, x.Arguments, x.ContentItems) {
			r.block("tool_identity")
			return
		}
		r.returning = nil
		return
	}
	if item.Item.Type == "reasoning" {
		r.reasoning(item.Item.ID, completed)
		return
	}
	if r.reasoningID != "" {
		r.block("reasoning")
		return
	}
	if !r.messageStarted && item.Item.Type == "dynamicToolCall" && !completed && item.Item.Status == "inProgress" && item.Item.Namespace == "" {
		r.offer = &toolOffer{turn: item.TurnID, id: sha256.Sum256([]byte(item.Item.ID)), alias: item.Item.Tool, args: sha256.Sum256(item.Item.Arguments)}
		return
	}
	switch item.Item.Type {
	case "agentMessage":
		if item.Item.Phase != "" && item.Item.Phase != "final_answer" {
			r.block("intermediate")
			return
		}
	default:
		r.block("unknown")
		return
	}
	r.messageStarted = true
	if completed {
		// An absent or null text field does not establish an empty answer.
		if item.Item.Text == nil {
			r.block("unknown")
			return
		}
		if r.seen || *item.Item.Text == "" {
			r.block("multiple")
		}
		r.seen = true
		r.final = sha256.Sum256([]byte(*item.Item.Text))
	}
	return
}

func (r *turnReceipt) reasoning(id string, completed bool) {
	switch {
	case r.turnID == "" || id == "" || r.messageStarted:
		r.block("reasoning")
	case !completed && r.reasoningID == "":
		r.reasoningID = id
	case completed && r.reasoningID == id:
		r.reasoningID = ""
		r.paired = true
	default:
		r.block("reasoning")
	}
}

// Read only routing fields. Never decode, persist or echo the payload.
func (r *turnReceipt) reasoningDelta(thread string, raw json.RawMessage) {
	var ref struct{ ThreadID, TurnID, ItemID string }
	if r.reasoningID == "" || json.Unmarshal(raw, &ref) != nil || ref.ThreadID != thread ||
		ref.TurnID != r.turnID || ref.ItemID != r.reasoningID {
		r.block("reasoning")
	}
}

func (r *turnReceipt) valid() bool {
	return r.returning == nil && r.offer == nil && r.reasoningID == "" && r.blocked == "" && r.seen && [sha256.Size]byte(r.visible.Sum(nil)) == r.final
}

func (s *rpc) continueTurn(req turn.Request, c *catalog, history []json.RawMessage, output []string, emit turn.Emit) error {
	previous := s.threads[req.Scope]
	delete(s.threads, req.Scope)
	id := previous.thread
	inject := history
	raw := false
	if s.pending != nil {
		id, raw = s.pending.thread, true
	} else if previous.matches(req, c, history) {
		raw = previous.rawItems > 0
		if s.path != nil {
			s.path.Mode = "continue"
		}
		inject = history[previous.items+1:]
	} else {
		if s.path != nil && s.path.Fallback == "" {
			s.path.Fallback = "no_checkpoint"
			if previous.thread != "" {
				s.path.Fallback = "history"
			}
		}
		var err error
		id, err = s.startThread(req, c)
		if err != nil {
			return err
		}
	}
	receipt := &turnReceipt{visible: sha256.New()}
	s.receipt = receipt
	defer func() { s.receipt = nil }()
	var err error
	if s.pending != nil {
		err = s.resumeTool(output, c, emit)
	} else {
		err = s.appendTurn(id, req, c, inject, emit)
	}
	if err != nil {
		return err
	}
	save := !s.retire && !c.ambiguousReply && receipt.valid()
	if s.path != nil {
		s.path.PairedReasoning = receipt.paired
		switch {
		case receipt.blocked != "":
			s.path.Decision = receipt.blocked
		case s.pending != nil:
			s.path.Decision = "tool_wait"
		case s.retire:
			s.path.Decision = "tool_rejected"
		case c.ambiguousReply:
			s.path.Decision = "unknown"
		case save:
			s.path.Decision = "text"
		default:
			s.path.Decision = "incomplete"
		}
	}
	if p := s.pending; p != nil {
		p.scope, p.items, p.prefix = req.Scope, len(req.Input), fingerprint(req, c, req.Input)
		return nil
	}
	if save {
		if s.threads == nil {
			s.threads = make(map[string]checkpoint)
		}
		cp := checkpoint{thread: id, items: len(history), reply: receipt.final}
		prefix := history
		if raw {
			cp.rawItems, prefix = len(req.Input), req.Input
		}
		cp.prefix = fingerprint(req, c, prefix)
		s.threads[req.Scope] = cp
	}
	return nil
}
