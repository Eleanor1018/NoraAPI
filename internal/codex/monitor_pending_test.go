package codex

import (
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestMonitorDefersRefreshForOutstandingTool(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	synctest.Test(t, func(t *testing.T) {
		const replies = `{"id":1,"result":{"rateLimits":{},"ordinaryUsageAllowed":true}}
{"id":2,"result":{"data":[{"id":"test"}]}}
`
		var wire strings.Builder
		r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
		defer r.Close()
		p := &process{rpc: newRPC(&wire, strings.NewReader(replies)), uses: 1, close: func() {}, cancel: func() {}}
		r.slot.proc = p
		m := account.Monitor(t.Context(), r, "codex", "test", 5*time.Second)
		defer m.Close()
		observed := m.AccountStatus()
		if observed == nil || observed.Login != account.Verified || observed.Blocked() {
			t.Fatal("missing initial probe")
		}
		initialLen := wire.Len()
		err := r.withProcess(t.Context(), &turn.Request{}, nil, nil, func(s *rpc, _ []string) error {
			s.pending = &pendingTool{}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		waiting := func() bool {
			r.slot.mu.Lock()
			defer r.slot.mu.Unlock()
			return r.slot.proc == p && p.uses == 3 && p.pending != nil && wire.Len() == initialLen
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if !waiting() || m.AccountStatus() != observed {
			t.Fatal("idle refresh interrupted pending tool or changed account evidence")
		}
		// A deferred refresh never overrides a denial on the next request.
		denied := false
		m.Observe(account.Snapshot{CheckedAt: time.Now().Unix(), Login: account.Verified, Limited: true, Allowed: &denied})
		if err := m.Run(t.Context(), turn.Request{Model: "test"}, nil); err != turn.ErrUnavailable || !waiting() {
			t.Fatal("quota denial failed to block tool reply")
		}
		m.Close()
		time.Sleep(toolIdleLimit - 10*time.Second)
		synctest.Wait()
		if r.slot.proc != nil {
			t.Fatal("probe extended tool lifetime")
		}
	})
}

type refreshWrites struct{ n atomic.Int32 }

func (w *refreshWrites) Write(b []byte) (int, error) {
	w.n.Add(1)
	return len(b), nil
}

// Start a periodic check one second after a foreground turn. A client
// arriving just over two seconds after the turn should not have to destroy the warm CLI.
func TestPeriodicProbeDoesNotConsumeRecentTurn(t *testing.T) {
	for _, preempt := range []bool{true, false} {
		name := "quiet"
		if preempt {
			name = "foreground"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const first = `{"id":1,"result":{"rateLimits":{},"ordinaryUsageAllowed":true}}
{"id":2,"result":{"data":[{"id":"m"}]}}
`
				const second = `{"id":3,"result":{"rateLimits":{},"ordinaryUsageAllowed":true}}
{"id":4,"result":{"data":[{"id":"m"}]}}
`
				reader, writer := io.Pipe()
				defer writer.Close()
				defer reader.Close()
				var wire refreshWrites
				r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
				defer r.Close()
				p := &process{rpc: newRPC(&wire, io.MultiReader(strings.NewReader(first), reader)), uses: 1, cancel: func() { reader.Close() }, close: func() {}}
				r.slot.proc = p
				m := account.Monitor(t.Context(), r, "codex", "m", 5*time.Second)
				defer m.Close()
				time.Sleep(4 * time.Second)
				if err := r.withProcess(t.Context(), &turn.Request{}, nil, nil, func(s *rpc, _ []string) error { s.started++; return nil }); err != nil {
					t.Fatal(err)
				}
				initial, deadline := wire.n.Load(), r.slot.idleUntil
				time.Sleep(2100 * time.Millisecond)
				synctest.Wait()
				if preempt {
					// An inadmissible model cancels the check without issuing a new RPC.
					if err := m.Run(t.Context(), turn.Request{Model: "other"}, nil); err != turn.ErrUnavailable {
						t.Fatalf("unexpected turn result %v", err)
					}
					if r.slot.proc != p || wire.n.Load() != initial || p.uses != 3 {
						t.Fatal("periodic check borrowed or killed the recently used CLI")
					}
				} else {
					if wire.n.Load() != initial {
						t.Fatal("probe began before the quiet interval")
					}
					time.Sleep(900 * time.Millisecond)
					synctest.Wait()
					if wire.n.Load() == initial {
						t.Fatal("idle probe never ran")
					}
					if _, err := io.WriteString(writer, second); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
					if r.slot.proc != p || p.uses != 4 {
						t.Fatal("idle probe did not complete")
					}
				}
				if !r.slot.idleUntil.Equal(deadline) {
					t.Fatal("foreground deadline moved")
				}
			})
		})
	}
}
