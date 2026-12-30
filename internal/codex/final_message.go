package codex

import (
	"io"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Some app-server responses have a complete agentMessage but no deltas.
// Keep the candidate only until the current stream ends. A delta makes it
// permanently ineligible, even if the final text is longer.
type finalMessage struct {
	id, text string
	complete bool
	unsafe   bool
	emitted  bool
}

func (f *finalMessage) observe(e itemEvent, completed bool) {
	if f.emitted || e.Item.Type != "agentMessage" {
		return
	}
	m := e.Item
	if e.ThreadID == "" || e.TurnID == "" || m.ID == "" || m.Phase != "final_answer" ||
		f.complete || m.Namespace != "" {
		f.unsafe = true
		return
	}
	if !completed {
		if f.id != "" || (m.Status != "" && m.Status != "inProgress") {
			f.unsafe = true
			return
		}
		f.id = m.ID
		if m.Text != nil {
			f.text = *m.Text
		}
		return
	}
	if f.id != m.ID || m.Text == nil || (m.Status != "" && m.Status != "completed") ||
		(f.text != "" && f.text != *m.Text) {
		f.unsafe = true
		return
	}
	f.complete, f.text = true, *m.Text
}

// Only the matching successful turn/completed can release a final-only
// message. Never reconstruct a suffix, use a reasoning item, or replay.
func (f *finalMessage) finish(s *rpc, r *turnReceipt, emit turn.Emit) error {
	if f.emitted {
		return nil
	}
	if cause := f.emptyCause(r, s.retire); cause != "" {
		if s.path != nil {
			s.path.EmptyCause = cause
		}
		return nil
	}
	if s.path != nil {
		s.path.FinalOnly = true
	}
	if r.visible != nil {
		_, _ = io.WriteString(r.visible, f.text)
	}
	return emit(turn.Event{Delta: f.text})
}

func (f *finalMessage) emptyCause(r *turnReceipt, retiring bool) string {
	switch {
	case f.unsafe || r.turnID == "" || r.returning != nil || r.offer != nil || r.reasoningID != "":
		return "ambiguous"
	case f.complete && f.text == "" && r.blocked == "multiple":
		return "empty_message"
	case r.blocked != "":
		return "ambiguous"
	case !r.messageStarted:
		return "no_message"
	case !f.complete || !r.seen || f.text == "":
		return "ambiguous"
	case retiring:
		return "final_without_delta"
	}
	return ""
}
