package textcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// An account monitor serializes calls. The mutex also guards idle expiry and
// shutdown. Only a single verified conversation may live in this slot.
type agySlot struct {
	mu     sync.Mutex
	p      *agyProcess
	idle   *time.Timer
	closed bool
}

type agyProcess struct {
	session
	cmd        *exec.Cmd
	cancel     context.CancelFunc
	in         io.WriteCloser
	stream     *agyStream
	login      os.FileInfo
	checkpoint agyCheckpoint
}

type agyCheckpoint struct {
	scope, choice  string
	items          int
	history, reply [sha256.Size]byte
}

func (r Runner) WithAgyReuse() Runner {
	if r.Provider == "antigravity" {
		r.slot = &agySlot{}
	}
	return r
}

func (r Runner) Close() {
	if r.slot != nil {
		r.slot.mu.Lock()
		defer r.slot.mu.Unlock()
		r.slot.closed = true
		r.slot.discard()
	}
}

func (slot *agySlot) discard() {
	if slot.idle != nil {
		slot.idle.Stop()
		slot.idle = nil
	}
	if p := slot.p; p != nil {
		p.cancel()
		_ = p.in.Close()
		_ = p.cmd.Wait()
		cleanupGroup(p.cmd)
		p.session.close()
		slot.p = nil
	}
}

func (slot *agySlot) expireAfter(d time.Duration) {
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		slot.mu.Lock()
		defer slot.mu.Unlock()
		if slot.idle == timer {
			slot.discard()
		}
	})
	slot.idle = timer
}

// The same scope is only a hint. Require the full prior transcript, the
// exact visible assistant reply, and a single new user message.
func (c agyCheckpoint) continuation(q turn.Request) []byte {
	n := c.items
	if c.scope != q.Scope || q.ToolChoice != c.choice || len(q.Input) != n+2 {
		return nil
	}
	answer, err := parseInputItem(q.Input[n])
	if err != nil || answer.Role != "assistant" || sha256.Sum256([]byte(answer.Content)) != c.reply {
		return nil
	}
	last, err := parseInputItem(q.Input[n+1])
	if err != nil || last.Role != "user" {
		return nil
	}
	prefix := q
	prefix.Input = q.Input[:n]
	history, err := buildTranscript(prefix)
	if err != nil || sha256.Sum256(history) != c.history {
		return nil
	}
	q.Input = q.Input[n+1:]
	delta, err := buildTranscript(q)
	if err != nil {
		return nil
	}
	return delta
}

func (r Runner) startAgy(ctx context.Context, model string) (*agyProcess, error) {
	s, err := r.openSession(model)
	if err != nil {
		return nil, err
	}
	live, cancel := context.WithCancel(context.Background())
	p := &agyProcess{session: s, cancel: cancel, cmd: r.command(live, s.dir, s.env, s.args)}
	defer func() {
		if p.cmd.Process == nil {
			cancel()
			s.close()
		}
	}()
	login, err := os.Lstat(r.agyLoginFile())
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	if err := r.agyIdentity(ctx, s); err != nil {
		return nil, err
	}
	p.login = login
	p.in, err = p.cmd.StdinPipe()
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		p.in.Close()
		return nil, turn.ErrUnavailable
	}
	if p.cmd.Start() != nil {
		return nil, turn.ErrUnavailable
	}
	p.stream = newAgyStream(out, model)
	return p, nil
}

func validScope(scope string) bool {
	_, err := hex.DecodeString(scope)
	return err == nil
}

func (r Runner) runAgy(ctx context.Context, q turn.Request, input []byte, emit turn.Emit) error {
	slot := r.slot
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.closed {
		return turn.ErrUnavailable
	}
	if slot.idle != nil {
		slot.idle.Stop()
		slot.idle = nil
	}
	r.slot = nil
	if len(q.Scope) != 64 || !validScope(q.Scope) {
		slot.discard()
		return r.Run(ctx, q, emit)
	}
	keep := false
	defer func() {
		if keep && ctx.Err() == nil && slot.p.stream.turns < 16 {
			slot.expireAfter(90 * time.Second)
		} else {
			slot.discard()
		}
	}()
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	send := input
	if p := slot.p; p != nil {
		login, err := os.Lstat(r.agyLoginFile())
		delta := p.checkpoint.continuation(q)
		if err != nil || p.model != q.Model || delta == nil || !sameAgyLogin(login, p.login) {
			slot.discard()
		} else {
			if err := r.agyIdentity(probeCtx, p.session); err != nil {
				return err
			}
			send = delta
		}
	}
	if slot.p == nil {
		p, err := r.startAgy(probeCtx, q.Model)
		if err != nil {
			return err
		}
		slot.p = p
	}
	p := slot.p
	stop := context.AfterFunc(ctx, p.cancel)
	defer func() {
		if !stop() {
			keep = false
		}
	}()
	if _, err := p.in.Write(agyInput(send)); err != nil {
		return turn.ErrUnavailable
	}
	reply, err := p.stream.next(emit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	p.checkpoint = agyCheckpoint{scope: q.Scope, choice: q.ToolChoice, items: len(q.Input), history: sha256.Sum256(input), reply: sha256.Sum256([]byte(reply))}
	keep = true
	return nil
}
