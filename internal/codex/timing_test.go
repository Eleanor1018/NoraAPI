package codex

import (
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
