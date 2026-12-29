package codex

import (
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Prepare covers thread creation and injection. Waiting starts before the
// generating RPC is sent, including the acknowledgment or the tool answer.
func (s *rpc) beginWait() {
	if s.path != nil {
		now := time.Now()
		s.path.PrepareMS = now.Sub(s.stage).Milliseconds()
		s.stage = now
	}
}

func (s *rpc) timeFirst(next turn.Emit) turn.Emit {
	return func(event turn.Event) error {
		if !s.stage.IsZero() && (event.Delta != "" || event.Call != nil) {
			s.path.WaitMS = time.Since(s.stage).Milliseconds()
			s.stage = time.Time{}
		}
		return next(event)
	}
}

// Only a new output item counts. Tool acknowledgements arrive as completed
// items and usage, keepalives and turn/start acknowledgements are separate.
func (s *rpc) markFirstEvent(kind string) {
	if s.path == nil || s.path.FirstEvent != "" || s.stage.IsZero() {
		return
	}
	switch kind {
	case "reasoning":
	case "agentMessage":
		kind = "message"
	case "dynamicToolCall":
		kind = "tool"
	default:
		return
	}
	if us := time.Since(s.stage).Microseconds(); us > 0 {
		s.path.FirstEvent, s.path.FirstEventUS = kind, us
	}
}
