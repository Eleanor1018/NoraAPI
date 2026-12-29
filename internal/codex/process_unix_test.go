//go:build unix

package codex

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

const listedFixture = `echo '{"id":4,"result":{"data":[{"id":"test"}]}}'
read -r auth
`

func TestWarmProbeAndAccountChange(t *testing.T) {
	for _, tc := range []struct {
		name, route, plan string
		want              error
	}{
		{"stable", "", "", nil},
		{"workspace", "new-workspace", "", errMismatch},
		{"plan", "", "free", errMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := probeFixture(t, listedFixture+`echo '{"id":5,"result":{"workspaceRouting":{"chatGPTAccountId":"`+tc.route+`"},"account":{"type":"chatgpt","email":"test@invalid.example","planType":"`+tc.plan+`"}}}'
read -r done`).WithReuse()
			defer r.Close()
			ctx, cancel := context.WithCancel(t.Context())
			_, err := r.Probe(ctx, "test", func(account.Snapshot) {})
			cancel()
			if err != nil || r.slot.proc == nil {
				t.Fatal("probe failed", err)
			}
			if lock, err := lockHome(); err == nil {
				lock.Close()
				t.Fatal("released active profile")
			}
			first := r.slot.proc.rpc
			called := false
			err = r.withServer(t.Context(), func(s *rpc) error {
				called = true
				if first != s {
					t.Fatal("late cancellation killed process")
				}
				if err := r.withServer(t.Context(), nil); !errors.Is(err, turn.ErrBusy) {
					t.Fatal("admitted concurrent request")
				}
				return nil
			})
			if !errors.Is(err, tc.want) || called != (tc.want == nil) || (r.slot.proc == nil) != (tc.want != nil) {
				t.Fatalf("err=%v called=%v", err, called)
			}
			r.Close()
			if err := r.withServer(t.Context(), nil); !errors.Is(err, turn.ErrUnavailable) {
				t.Fatal("closed runner reopened")
			}
			lock, err := lockHome()
			if err != nil {
				t.Fatal("retained home after shutdown", err)
			}
			lock.Close()
		})
	}
}

func TestRetireCancelledOrIncompleteProbe(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		cancel       bool
	}{
		{"cancel", "exec sleep 20", true},
		{"incomplete", `echo '{"id":4,"error":{"code":1}}'`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := probeFixture(t, tc.script).WithReuse()
			defer r.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			start := time.Now()
			_, err := r.Probe(ctx, "test", func(account.Snapshot) {
				if tc.cancel {
					cancel()
				}
			})
			if err != nil || r.slot.proc != nil || time.Since(start) > 5*time.Second {
				t.Fatal("probe not retired", err)
			}
		})
	}
}

func TestProcessLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			uses, threads int
			retire        bool
		}{
			{"idle", 1, 1, false}, {"uses", maxProcessUses - 1, 1, false}, {"threads", 1, maxThreads, false}, {"tool", 1, 1, true},
		} {
			var closed atomic.Bool
			r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
			r.slot.proc = &process{rpc: &rpc{started: tc.threads, retire: tc.retire}, uses: tc.uses, cancel: func() {}, close: func() { closed.Store(true) }}
			if err := r.withServer(t.Context(), func(*rpc) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if tc.name == "idle" {
				if closed.Load() {
					t.Fatal("premature expiry")
				}
				time.Sleep(idleLimit + time.Second)
				synctest.Wait()
			}
			if !closed.Load() || r.slot.proc != nil {
				t.Errorf("%s lease survived", tc.name)
			}
		}
	})
}

func TestIdleCleanupIsNotAnActiveRequest(t *testing.T) {
	r := Runner{}.WithReuse()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Model an idle timer holding the lifecycle mutex while it releases the
	// home lock. A waiting caller must recheck cancellation, not report busy.
	r.slot.mu.Lock()
	released := make(chan struct{})
	time.AfterFunc(25*time.Millisecond, func() {
		cancel()
		r.slot.mu.Unlock()
		close(released)
	})
	err := r.withServer(ctx, nil)
	<-released
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("idle cleanup rejected request: %v", err)
	}
}

func TestWaitingToolReleasesProfile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var closed atomic.Bool
		r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
		defer r.Close()
		r.slot.proc = &process{rpc: &rpc{}, uses: 1, cancel: func() {}, close: func() { closed.Store(true) }}
		if err := r.withServer(t.Context(), func(s *rpc) error { s.pending = &pendingTool{}; return nil }); err != nil {
			t.Fatal(err)
		}
		if closed.Load() {
			t.Fatal("premature cleanup")
		}
		time.Sleep(toolIdleLimit + time.Millisecond)
		synctest.Wait()
		if !closed.Load() || r.slot.proc != nil {
			t.Fatal("unresolved tool retained")
		}
	})
}

func TestStartupIncludesIdleCleanup(t *testing.T) {
	r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
	defer r.Close()
	r.slot.proc = &process{rpc: &rpc{}, uses: 1, cancel: func() {}, close: func() {}}
	// Simulate an idle cleanup already holding the lifecycle mutex. Wait
	// until the client claims the lease before starting the delay.
	const delay = 25 * time.Millisecond
	r.slot.mu.Lock()
	go func() {
		for !r.slot.leased.Load() {
			runtime.Gosched()
		}
		time.Sleep(delay)
		r.slot.mu.Unlock()
	}()
	path := new(telemetry.RunnerPath)
	err := r.withServer(turn.WithPath(t.Context(), path), func(*rpc) error { return nil })
	if err != nil || path.StartupMS < delay.Milliseconds() {
		t.Fatalf("cleanup missing from startup: %+v err=%v", path, err)
	}
}

func TestScheduledProbeRotatesBlankProcessBeforeRetirement(t *testing.T) {
	r := probeFixture(t, listedFixture).WithReuse()
	defer r.Close()
	probe := func() *process {
		t.Helper()
		a, err := r.Probe(t.Context(), "test", nil)
		if err != nil || a.Login != account.Verified || a.Listed == nil || !*a.Listed {
			t.Fatalf("probe: %+v, %v", a, err)
		}
		r.slot.mu.Lock()
		defer r.slot.mu.Unlock()
		p := r.slot.proc
		if p == nil || !p.warmIdle() {
			t.Fatal("no verified blank CLI after probe")
		}
		return p
	}
	old := probe()
	r.slot.mu.Lock()
	old.uses = rotateAfter - 1
	r.slot.mu.Unlock()
	if p := probe(); p == old || p.uses != 1 {
		t.Fatalf("expected one check on a fresh CLI, same=%v uses=%d", p == old, p.uses)
	}
}
