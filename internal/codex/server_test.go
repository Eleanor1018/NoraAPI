package codex

import (
	"bytes"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"strings"
	"testing"
)

func TestStream(t *testing.T) {
	const delta = `{"method":"item/agentMessage/delta","params":{"threadId":"t","delta":"hi"}}` + "\n"
	for _, tc := range []struct {
		last string
		want error
	}{
		{`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"completed"}}}`, nil},
		{`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"failed","error":{"codexErrorInfo":"usageLimitExceeded"}}}}`, turn.ErrQuota},
		{`{"method":"turn/completed","params":{"threadId":"other","turn":{"status":"completed"}}}`, turn.ErrUnavailable},
		{`{"method":"item/commandExecution/requestApproval","id":1}`, turn.ErrUnavailable},
		{"", turn.ErrUnavailable},
	} {
		var out string
		s := newRPC(new(bytes.Buffer), strings.NewReader(delta+tc.last))
		err := s.stream("t", nil, func(e turn.Event) error { out += e.Delta; return nil })
		if err != tc.want || out != "hi" {
			t.Fatalf("%q => %s %v", tc.last, out, err)
		}
	}
}
