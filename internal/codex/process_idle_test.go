package codex

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestProcessDeadlineFollowsOnlyUserTurns(t *testing.T) {
	for _, tc := range []string{"probe", "turn"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
				defer r.Close()
				var closed atomic.Bool
				r.slot.proc = &process{rpc: &rpc{}, uses: 1, close: func() { closed.Store(true) }, cancel: func() {}}
				run := func() error {
					return r.withProcess(t.Context(), &turn.Request{}, nil, nil, func(*rpc, []string) error { return nil })
				}
				if err := run(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(idleLimit - time.Second)
				if tc == "probe" {
					if err := r.withServer(t.Context(), func(*rpc) error { return nil }); err != nil {
						t.Fatal(err)
					}
				} else if err := run(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if closed.Load() != (tc == "probe") {
					t.Fatalf("first deadline: closed=%v", closed.Load())
				}
				time.Sleep(idleLimit)
				synctest.Wait()
				if !closed.Load() || r.slot.proc != nil {
					t.Fatal("missed final deadline")
				}
			})
		})
	}
}

func TestExpiredToolCannotWinDelayedTimerRace(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	synctest.Test(t, func(t *testing.T) {
		q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64),
			Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"read"}`)},
			Input: []json.RawMessage{turn.TextMessage("user", "first")}}
		c, _, err := prepare(q)
		if err != nil {
			t.Fatal(err)
		}
		pending := &pendingTool{scope: q.Scope, items: 1, prefix: fingerprint(q, c, q.Input), call: toolDigest(turn.Call{ID: "a", Name: "read", Arguments: "{}"})}
		q.Input = append(q.Input,
			json.RawMessage(`{"type":"function_call","call_id":"a","name":"read","arguments":"{}"}`),
			json.RawMessage(`{"type":"function_call_output","call_id":"a","output":"ok"}`))
		if _, ok := pending.matches(q, c); !ok {
			t.Fatal("invalid fixture")
		}
		r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
		defer r.Close()
		closed := false
		r.slot.proc = &process{rpc: &rpc{pending: pending}, uses: 1, cancel: func() {}, close: func() { closed = true }}
		r.slot.expire()
		// Simulate a timer callback that cannot get CPU time before the borrower.
		r.slot.idle.Stop()
		time.Sleep(toolIdleLimit)
		err = r.withProcess(t.Context(), &q, c, nil, func(*rpc, []string) error { t.Fatal("reused expired tool"); return nil })
		if err != turn.ErrUnavailable || !closed {
			t.Fatalf("closed=%v err=%v", closed, err)
		}
	})
}
