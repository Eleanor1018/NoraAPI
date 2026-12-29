package codex

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// One process per Runner, never a global cache. Requests and account probes
// already serialize through account.Monitor. Keep that invariant here too.
type processSlot struct {
	leased      atomic.Bool
	mu          sync.Mutex
	proc        *process
	idle        *time.Timer
	idleUntil   time.Time
	closed      bool
	threadLimit int // Zero uses the default budget.
}

type process struct {
	*rpc
	cancel context.CancelFunc
	close  func()
	uses   int
	served bool // A foreground lease permanently disables probe-based renewal.
}

const (
	idleLimit      = 90 * time.Second
	probeIdleLimit = account.RefreshInterval + 15*time.Second
	toolIdleLimit  = 15 * time.Second
	rotateAfter    = 32
	maxProcessUses = 128
	maxThreads     = 8
)

// After the rotation point a process may finish existing conversations,
// but must never create another thread.
func (p *process) full(limit int) bool {
	if limit == 0 {
		limit = maxThreads
	}
	return p.uses >= rotateAfter || p.started >= limit
}

// WithReuse shares the isolated CLI across calls on the returned Runner.
// The caller must Close it after stopping its account monitor.
func (r Runner) WithReuse() Runner {
	r.slot = &processSlot{}
	return r
}

func (r Runner) Close() {
	if r.slot == nil {
		return
	}
	slot := r.slot
	slot.mu.Lock()
	defer slot.mu.Unlock()
	slot.closed = true
	slot.discard()
}

func (s *processSlot) discard() {
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	if s.proc != nil {
		s.proc.close()
		s.proc = nil
	}
}

func (p *process) warmIdle() bool {
	return p.probeReady && !p.served && p.started == 0 && p.pending == nil
}

func (s *processSlot) expire() {
	if s.idle != nil {
		s.idle.Stop()
	}
	var timer *time.Timer
	limit := idleLimit
	if s.proc.pending != nil {
		limit = toolIdleLimit
	} else if s.proc.warmIdle() {
		limit = probeIdleLimit
	}
	s.idleUntil = time.Now().Add(limit)
	timer = time.AfterFunc(limit, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.idle == timer {
			s.discard()
		}
	})
	s.idle = timer
}

func (r Runner) withServer(ctx context.Context, fn func(*rpc) error) error {
	return r.withProcess(ctx, nil, nil, nil, func(s *rpc, _ []string) error { return fn(s) })
}

func (r Runner) withProcess(ctx context.Context, req *turn.Request, c *catalog, history []json.RawMessage, fn func(*rpc, []string) error) error {
	slot := r.slot
	if slot == nil {
		slot = &processSlot{}
	}
	// Include waiting for idle cleanup and retiring a mismatched process.
	start := time.Now()
	// Only a concurrent borrower is busy. Idle teardown holds the lifecycle
	// lock until it releases the CLI home and is safe to wait for.
	if !slot.leased.CompareAndSwap(false, true) {
		return turn.ErrBusy
	}
	defer slot.leased.Store(false)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.closed {
		return turn.ErrUnavailable
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Timer delivery may lag. Never let a late borrower, including an exact
	// tool reply, resurrect an expired process. Probes never extend a user deadline.
	if slot.idle != nil {
		if !time.Now().Before(slot.idleUntil) {
			slot.discard()
		} else if req != nil {
			slot.idle.Stop()
			slot.idle = nil
		}
	}
	// The last probe on a blank process would otherwise retire it on
	// return. Use that scheduled check to verify its replacement instead.
	if p := slot.proc; req == nil && p != nil && p.warmIdle() && p.uses >= rotateAfter-1 {
		slot.discard()
	}
	// An unanswered tool owns the CLI until one exact continuation.
	// A probe or different request starts fresh before any RPC is sent.
	path := turn.Path(ctx)
	var output []string
	if p := slot.proc; p != nil && p.pending != nil {
		var ok bool
		if req != nil {
			output, ok = p.pending.matches(*req, c)
		}
		if !ok {
			if path != nil {
				path.Fallback = "tool_mismatch"
			}
			slot.discard()
		}
	} else if p != nil && p.full(slot.threadLimit) && req != nil {
		// A full process can still serve probes and exact continuations.
		// Rotate before any request that would create another thread.
		previous := p.threads[req.Scope]
		if !validScope(req.Scope) || !previous.matches(*req, c, history) {
			if path != nil && previous.thread != "" {
				path.Fallback = "history"
			}
			slot.discard()
		}
	}
	if path != nil {
		path.ProcessReused = slot.proc != nil
	}
	if slot.proc == nil {
		p, err := r.startProcess()
		if err != nil {
			return err
		}
		slot.proc = p
	}
	p := slot.proc
	p.served = p.served || req != nil
	p.probeReady = false
	p.path = path
	defer func() { p.path = nil }()
	// A request owns cancellation only for its lease. A late cancellation
	// cannot kill the next request or reinsert an interrupted process.
	stop := context.AfterFunc(ctx, p.cancel)
	keep := false
	defer func() {
		exhausted := p.uses >= maxProcessUses || (p.full(slot.threadLimit) && p.pending == nil && len(p.threads) == 0)
		if exhausted && path != nil && (path.Decision == "text" || path.Decision == "tool_wait") {
			path.Decision = "process_limit"
		}
		if !stop() || !keep || ctx.Err() != nil || p.retire || r.slot == nil || exhausted {
			slot.discard()
		} else if slot.idle == nil || p.warmIdle() {
			slot.expire()
		}
	}()
	if p.uses == 0 {
		if err := p.initialize(); err != nil {
			return err
		}
	}
	if path != nil {
		path.StartupMS = time.Since(start).Milliseconds()
		start = time.Now()
	}
	if len(r.offlineArgs) == 0 {
		oldID, oldPlan := p.accountID, p.plan
		if err := p.verifyAccount(r.Account, r.ExpectedPlan); err != nil {
			return err
		}
		if p.uses > 0 && (oldID != p.accountID || oldPlan != p.plan) {
			return errMismatch
		}
	}
	if path != nil {
		path.VerifyMS = time.Since(start).Milliseconds()
	}
	// Account verification can outlive a disconnected client.
	if err := ctx.Err(); err != nil {
		return err
	}
	p.uses++
	err := fn(p.rpc, output)
	keep = err == nil
	return err
}

// The lifetime belongs to the slot. Closing the process releases its private
// working directory and the exclusive CLI profile lock together.
func (r Runner) startProcess() (*process, error) {
	lock, err := lockHome()
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	dir, err := os.MkdirTemp("", "nora-turn-")
	if err != nil {
		lock.Close()
		return nil, turn.ErrUnavailable
	}
	ctx, cancel := context.WithCancel(context.Background())
	cleanup := func() { cancel(); _ = os.RemoveAll(dir); _ = lock.Close() }
	args := []string{"app-server", "--stdio", "--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-c", "check_for_update_on_startup=false", "-c", `cli_auth_credentials_store="file"`, "-c", `model_provider="openai"`}
	cmd := r.command(ctx, dir, append(args, r.offlineArgs...)...)
	if len(r.offlineArgs) > 0 {
		cmd.Env = append(cmd.Env, "OPENAI_API_KEY=offline-placeholder")
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, turn.ErrUnavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		cleanup()
		return nil, turn.ErrUnavailable
	}
	if cmd.Start() != nil {
		in.Close()
		out.Close()
		cleanup()
		return nil, turn.ErrUnavailable
	}
	s := newRPC(in, out)
	return &process{rpc: s, cancel: cancel, close: func() {
		// EOF on an unanswered dynamic tool may be interpreted as an error
		// result. Stop the process group before closing the pipe.
		if s.pending != nil {
			_ = cmd.Cancel()
		}
		_ = in.Close()
		kill := time.AfterFunc(2*time.Second, cancel)
		_, _ = io.Copy(io.Discard, out)
		_ = cmd.Wait()
		kill.Stop()
		cleanup()
	}}, nil
}
