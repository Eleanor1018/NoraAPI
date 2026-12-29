package codex

import (
	"crypto/sha256"
	"io"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const (
	fstart = `{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"type":"agentMessage","id":"a","phase":"final_answer","text":""}}}` + "\n"
	fend   = `{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"type":"agentMessage","id":"a","phase":"final_answer","text":"hello"}}}` + "\n"
	fdone  = `{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"completed"}}}` + "\n"
	fdelta = `{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"u","delta":"he"}}` + "\n"
	fpair  = fstart + fend
)

func TestFinalOnlyRequiresOneProvenAnswer(t *testing.T) {
	for _, tc := range []struct{ name, stream, want, cause string }{
		{"unique", fpair, "hello", ""},
		{"initial copy", strings.Replace(fstart, `"text":""`, `"text":"hello"`, 1) + fend, "hello", ""},
		{"partial", fstart + fdelta + fend, "he", ""},
		{"late delta", fpair + fdelta, "he", ""},
		{"no answer", "", "", "no_message"},
		{"empty", strings.Replace(fpair, "hello", "", 1), "", "empty_message"},
		{"missing phase", strings.ReplaceAll(fpair, `"phase":"final_answer",`, ""), "", "ambiguous"},
		{"mismatched copy", strings.Replace(fstart, `"text":""`, `"text":"wrong"`, 1) + fend, "", "ambiguous"},
		{"commentary", strings.ReplaceAll(fpair, "final_answer", "commentary"), "", "ambiguous"},
		{"unmatched", fend, "", "ambiguous"},
		{"two", fpair + fpair, "", "ambiguous"},
		{"partial second", fpair + fstart, "", "ambiguous"},
		{"wrong turn", fstart + strings.Replace(fend, `"u"`, `"v"`, 1), "", "ambiguous"},
		{"wrong thread", fstart + strings.Replace(fend, `"t"`, `"other"`, 1), "", "ambiguous"},
		{"wrong ID", fstart + strings.Replace(fend, `"a"`, `"other"`, 1), "", "ambiguous"},
		{"compaction", fpair + `{"method":"thread/compacted"}` + "\n", "", "ambiguous"},
		{"known error", fpair + `{"method":"error","params":{"threadId":"t"}}` + "\n", "", "ambiguous"},
		{"reasoning only", strings.ReplaceAll(fpair, "agentMessage", "reasoning"), "", "no_message"},
		{"unfinished reasoning", strings.Replace(fstart, "agentMessage", "reasoning", 1) + fpair, "", "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tracked := range []bool{true, false} {
				s := newRPC(io.Discard, strings.NewReader(tc.stream+fdone))
				s.path = &telemetry.RunnerPath{}
				if tracked {
					s.receipt = &turnReceipt{visible: sha256.New()}
				}
				var got strings.Builder
				err := s.stream("t", "u", nil, func(e turn.Event) error { got.WriteString(e.Delta); return nil })
				if err != nil || got.String() != tc.want || s.path.EmptyCause != tc.cause || s.path.FinalOnly != (tc.want == "hello") {
					t.Fatalf("tracked=%t got %q, err=%v, path=%+v", tracked, got.String(), err, s.path)
				}
				if tracked && s.receipt.valid() != (tc.want == "hello") {
					t.Fatal("incorrect continuation eligibility")
				}
			}
		})
	}
}

func TestFinalOnlyWaitsForSuccessAndPropagatesWriteFailures(t *testing.T) {
	for _, tail := range []string{"", strings.Replace(fdone, `"u"`, `"x"`, 1), strings.Replace(fdone, `"completed"`, `"failed"`, 1), fdone} {
		s := newRPC(io.Discard, strings.NewReader(fpair+tail))
		calls := 0
		err := s.stream("t", "u", nil, func(turn.Event) error { calls++; return io.ErrClosedPipe })
		if tail == fdone {
			if calls != 1 || err != io.ErrClosedPipe {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		} else if calls != 0 || err == nil {
			t.Fatalf("premature emission: %d %v", calls, err)
		}
	}
}
