package codex

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestTerminalModelDenial(t *testing.T) {
	const denied = "The 'sol' model is not supported when using Codex with a ChatGPT account."
	for _, tc := range []struct {
		code, msg, status, id string
		want                  error
	}{
		{"modelNotFound", "", "failed", "u", turn.ErrModelDenied},
		{"badRequest", denied, "failed", "u", turn.ErrModelDenied},
		{"badRequest", "invalid prompt", "failed", "u", turn.ErrUnavailable},
		{"badRequest", denied + " extra", "failed", "u", turn.ErrUnavailable},
		{"badRequest", "The 'other' model is not supported when using Codex with a ChatGPT account.", "failed", "u", turn.ErrUnavailable},
		{"modelNotFound", "", "interrupted", "u", turn.ErrUnavailable},
		{"modelNotFound", "", "failed", "different", turn.ErrUnavailable},
		{"usageLimitExceeded", denied, "failed", "u", turn.ErrQuota},
		{"contextWindowExceeded", denied, "failed", "u", turn.ErrInvalid},
	} {
		var buf bytes.Buffer
		json.NewEncoder(&buf).Encode(object{"method": "turn/completed", "params": object{"threadId": "t", "turn": object{"id": tc.id, "status": tc.status, "error": object{"codexErrorInfo": tc.code, "message": tc.msg}}}})
		s := newRPC(new(bytes.Buffer), &buf)
		if got := s.stream("t", "u", &catalog{model: "sol"}, nil); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}
