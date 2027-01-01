package textcli

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// One process can wait for one client-side result. No HTTP callbacks, gateway
// credentials or request contexts survive the handoff.
type toolSlot struct {
	mu      sync.Mutex
	pending *toolJob
	closed  bool
}
type toolJob struct {
	scope string
	agy   *agyProcess
	session
	ctx     context.Context
	cancel  context.CancelFunc
	updates chan account.Snapshot
	events  chan turn.Event
	result  chan string
	done    chan struct{}
	err     error // read after done
	match   handoff
	expiry  *time.Timer
}

func (r Runner) WithAgyMCP() Runner {
	if r.Provider == "antigravity" && r.Home != "" && r.Account != "" && r.Key == "" {
		r.sdk = &toolSlot{}
	}
	return r
}

func (r Runner) WithClaudeSDK() Runner {
	if r.Provider == "claude" && r.Home != "" && r.Account != "" && r.Key == "" {
		r.sdk = &toolSlot{}
	}
	return r
}

func (r Runner) BeforeRefresh(context.Context) error {
	if r.sdk != nil {
		r.sdk.mu.Lock()
		defer r.sdk.mu.Unlock()
		if r.sdk.pending != nil {
			return turn.ErrBusy
		}
	}
	return nil
}

func (s *toolSlot) discard() {
	if j := s.pending; j != nil {
		s.pending = nil
		if j.expiry != nil {
			j.expiry.Stop()
		}
		j.cancel()
		<-j.done
	}
}

// Called with the slot locked. Only an emitted, timed handoff outlives the request.
func (s *toolSlot) finishTurn() {
	if s.pending != nil && s.pending.expiry == nil {
		s.discard()
	}
}

func (j *toolJob) send(e turn.Event) error {
	select {
	case <-j.ctx.Done():
		return j.ctx.Err()
	case j.events <- e:
		return nil
	}
}

func (j *toolJob) exchange(c turn.Call) (string, error) {
	if err := j.send(turn.Event{Call: &c}); err != nil {
		return "", err
	}
	select {
	case <-j.ctx.Done():
		return "", j.ctx.Err()
	case text := <-j.result:
		return text, nil
	}
}

func (r Runner) verifyToolSession(ctx context.Context, s session, publish func(account.Snapshot)) (account.Snapshot, error) {
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if r.Provider == "antigravity" {
		return account.Snapshot{}, r.agyIdentity(check, s)
	}
	a, err := r.claudeProbe(check, s.dir, s.env)
	if err != nil {
		return a, err
	}
	if publish != nil {
		publish(a)
	}
	if a.Login != account.Verified || !a.Valid() || a.Blocked() {
		return a, turn.ErrUnavailable
	}
	return a, nil
}

// RunObserved holds the slot mutex during foreground work. When exchange
// suspends the CLI, only an exact continuation may consume the pending call.
func (r Runner) toolTurn(ctx context.Context, q turn.Request, emit turn.Emit, publish func(account.Snapshot)) (err error) {
	slot := r.sdk
	if slot.closed || !handoffScope.MatchString(q.Scope) || q.ToolChoice != "" && q.ToolChoice != "auto" {
		return turn.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	j := slot.pending
	if j != nil {
		if j.scope != q.Scope {
			// Distinguish an unrelated new request from a cross-key result.
			q.Tools = nil
			if _, err := buildTranscript(q); err != nil {
				return turn.ErrInvalid
			}
			return turn.ErrBusy
		}
		text, err := j.match.output(q)
		if err != nil {
			return err
		}
		if !j.expiry.Stop() {
			slot.discard()
			return turn.ErrInvalid
		}
		// A later native call may suspend the same job again. Clear the
		// previous timer only after proving its callback cannot run.
		j.expiry = nil
		defer slot.finishTurn()
		if j.agy != nil && !j.agy.current(r) {
			return turn.ErrUnavailable
		}
		if _, err = r.verifyToolSession(ctx, j.session, publish); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case j.result <- text:
		case <-ctx.Done():
			return ctx.Err()
		case <-j.done:
			return turn.ErrUnavailable
		}
	} else {
		// Resumes validate the entire original declaration set via the
		// checkpoint. Only the first dispatch needs to parse it.
		var tools []clientTool
		if r.Provider == "antigravity" {
			tools, err = agyDeclarations(q.Tools)
		} else {
			_, err = clientToolDeclaration(q.Tools)
		}
		if err != nil {
			return err
		}
		plain := q
		plain.Tools = nil
		input, err := buildTranscript(plain)
		if err != nil {
			return err
		}
		// Release the text session's isolated home lock before starting a
		// tool job. A pending job owns the home until completion or expiry.
		if r.slot != nil {
			r.slot.mu.Lock()
			r.slot.discard()
			r.slot.mu.Unlock()
		}
		s, err := r.openSession(q.Model)
		if err != nil {
			return err
		}
		a, err := r.verifyToolSession(ctx, s, publish)
		if err != nil {
			s.close()
			return err
		}
		life, stop := context.WithTimeout(context.Background(), 10*time.Minute)
		j = &toolJob{scope: q.Scope, session: s, ctx: life, cancel: stop, updates: make(chan account.Snapshot), events: make(chan turn.Event), result: make(chan string), done: make(chan struct{})}
		if r.Provider == "antigravity" {
			login, e := os.Lstat(r.agyLoginFile())
			if e != nil {
				stop()
				s.close()
				return turn.ErrUnavailable
			}
			j.agy = &agyProcess{binary: r.Binary, home: r.Home, account: r.Account, login: login}
		}
		slot.pending = j
		defer slot.finishTurn()
		go func() {
			defer close(j.done)
			defer stop()
			defer s.close()
			if r.Provider == "antigravity" {
				j.err = r.runAgyTool(life, s, input, tools, j)
				return
			}
			j.err = r.runClaudeSDK(life, s, input, q.Tools, j.send, j.exchange, func(line []byte) error {
				before := a
				err := claudeSignal(line, &a)
				if a.Primary != before.Primary || a.Secondary != before.Secondary {
					// Only deliver observations while serving an attached request.
					select {
					case j.updates <- a:
					case <-life.Done():
						return life.Err()
					}
				}
				return err
			})
		}()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-j.done:
			if r.Provider == "claude" && (errors.Is(j.err, account.ErrLogin) || errors.Is(j.err, account.ErrMismatch)) {
				return errors.Join(j.err, account.ErrRestartRequired)
			}
			return j.err
		case a := <-j.updates:
			if publish != nil {
				publish(a)
			}
		case e := <-j.events:
			if e.Call != nil {
				if j.agy == nil && j.match.items != 0 {
					return turn.ErrToolBlocked
				}
				j.match, err = checkpoint(q, *e.Call)
				if err != nil {
					return err
				}
			}
			if err := emit(e); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if e.Call != nil {
				j.expiry = time.AfterFunc(15*time.Second, func() {
					slot.mu.Lock()
					defer slot.mu.Unlock()
					if slot.pending == j {
						slot.discard()
					}
				})
				return nil
			}
		}
	}
}
