package codex

import (
	"strings"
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
