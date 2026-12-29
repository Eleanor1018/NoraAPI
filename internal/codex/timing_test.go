package codex

import (
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestCLIFirstEventTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &telemetry.RunnerPath{}
		s := rpc{path: p, stage: time.Now()}
		var events int
		emit := s.timeFirst(func(turn.Event) error { events++; return nil })
		time.Sleep(12 * time.Millisecond)
		s.beginWait()
		time.Sleep(9 * time.Millisecond)
		_ = emit(turn.Event{Usage: &telemetry.Usage{}})
		_ = emit(turn.Event{KeepAlive: true})
		time.Sleep(15 * time.Millisecond)
		_ = emit(turn.Event{Call: &turn.Call{}})
		time.Sleep(time.Second)
		_ = emit(turn.Event{Delta: "late"})
		if p.PrepareMS != 12 || p.WaitMS != 24 || events != 4 {
			t.Fatal("content boundary", p, events)
		}
	})
}

func TestWaitStartsBeforeFirstAttributedItem(t *testing.T) {
	const wire = `{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":2}}}}
{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"type":"dynamicToolCall","id":"old"}}}
{"method":"item/started","params":{"threadId":"t","turnId":"other","item":{"type":"agentMessage","id":"x"}}}
{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"type":"reasoning","id":"r"}}}
{"method":"item/completed","params":{"threadId":"t","turnId":"u","item":{"type":"reasoning","id":"r"}}}
{"method":"item/started","params":{"threadId":"t","turnId":"u","item":{"type":"agentMessage","id":"a"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"u","delta":"hi"}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u","status":"completed"}}}
`
	synctest.Test(t, func(t *testing.T) {
		s := newRPC(io.Discard, strings.NewReader(wire))
		s.path, s.stage = &telemetry.RunnerPath{Mode: "new"}, time.Now()
		s.beginWait()
		time.Sleep(13 * time.Millisecond)
		emit := s.timeFirst(func(e turn.Event) error {
			if e.Usage != nil {
				time.Sleep(4 * time.Millisecond)
			}
			return nil
		})
		if err := s.stream("t", "u", nil, emit); err != nil {
			t.Fatal(err)
		}
		if s.path.FirstEvent != "reasoning" || s.path.FirstEventUS != 17000 || s.path.WaitMS != 17 {
			t.Fatalf("wrong timing boundary %+v", s.path)
		}
	})
}
