package textcli

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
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
	cmd                   *exec.Cmd
	cancel                context.CancelFunc
	in                    io.WriteCloser
	stream                *agyStream
	login                 os.FileInfo
	binary, home, account string
	checkpoint            agyCheckpoint
}

type agyCheckpoint struct {
	items          int
	history, reply [sha256.Size]byte
}

type agyPrompt struct {
	input []byte
	next  agyCheckpoint
	reuse bool
}

func (r Runner) WithAgyReuse() Runner {
	if r.Provider == "antigravity" {
		r.slot = &agySlot{}
	}
	return r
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

// Hash the original, length-delimited items in one pass. A matching prefix
// was validated on an earlier turn. Re-parsing it would also lose distinctions
// such as the boundary between two input_text parts. Never retain the text.
func (c agyCheckpoint) prepare(q turn.Request) (agyPrompt, error) {
	h := sha256.New()
	var size [8]byte
	write := func(raw []byte) {
		binary.BigEndian.PutUint64(size[:], uint64(len(raw)))
		h.Write(size[:])
		h.Write(raw)
	}
	write([]byte(q.Scope))
	write([]byte(q.Model))
	write([]byte(q.ToolChoice))
	write([]byte(q.Instructions))
	match := c.items > 0 && len(q.Input) == c.items+2 && len(q.Tools) == 0 && q.Effort == ""
	for i, raw := range q.Input {
		if match && i == c.items {
			match = [sha256.Size]byte(h.Sum(nil)) == c.history
		}
		write(raw)
	}
	next := agyCheckpoint{items: len(q.Input), history: [sha256.Size]byte(h.Sum(nil))}
	if match {
		answer, err := parseInputItem(q.Input[c.items])
		if err == nil && answer.Role == "assistant" && sha256.Sum256([]byte(answer.Content)) == c.reply {
			last, err := parseInputItem(q.Input[c.items+1])
			if err == nil && last.Role == "user" {
				// The CLI already has the task and the unchanged instructions.
				input, err := encodeTranscript("", "", []message{last})
				return agyPrompt{input: input, next: next, reuse: true}, err
			}
		}
	}
	input, err := buildTranscript(q)
	return agyPrompt{input: input, next: next}, err
}

// A copied Runner may have switched profiles while sharing the slot. Bind
// the running process to its original profile and the same login file.
func (p *agyProcess) current(r Runner) bool {
	if r.Provider != "antigravity" || r.Key != "" || r.Binary != p.binary || r.Home != p.home || r.Account != p.account {
		return false
	}
	login, err := os.Lstat(r.agyLoginFile())
	return err == nil && sameAgyLogin(login, p.login)
}

func (r Runner) startAgy(ctx context.Context, model string) (*agyProcess, error) {
	s, err := r.openSession(model)
	if err != nil {
		return nil, err
	}
	live, cancel := context.WithCancel(context.Background())
	p := &agyProcess{
		session: s, cancel: cancel, cmd: r.command(live, s.dir, s.env, s.args),
		binary: r.Binary, home: r.Home, account: r.Account,
	}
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
	if !p.current(r) {
		return nil, turn.ErrUnavailable
	}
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

func (r Runner) runAgy(ctx context.Context, q turn.Request, emit turn.Emit) error {
	slot := r.slot
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.closed {
		return turn.ErrUnavailable
	}
	if slot.idle != nil {
		// Its callback may be waiting behind a probe holding this mutex.
		if !slot.idle.Stop() {
			slot.discard()
		}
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
	var prev agyCheckpoint
	if p := slot.p; p != nil && p.current(r) {
		prev = p.checkpoint
	}
	prompt, err := prev.prepare(q)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if prompt.reuse {
		if err := r.agyIdentity(probeCtx, slot.p.session); err != nil {
			return err
		}
		if !slot.p.current(r) {
			return turn.ErrUnavailable
		}
	} else {
		slot.discard()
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
	if _, err := p.in.Write(agyInput(prompt.input)); err != nil {
		return turn.ErrUnavailable
	}
	reply, err := p.stream.next(emit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	p.checkpoint = prompt.next
	p.checkpoint.reply = sha256.Sum256([]byte(reply))
	keep = true
	return nil
}
