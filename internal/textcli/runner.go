// Package textcli runs a single text-only turn in an isolated CLI process.
// Native client tools are supported by the direct Messages and Gemini routes.
package textcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/clihome"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type Runner struct {
	sdk                   *toolSlot
	slot                  *agySlot
	Provider, Binary, Key string
	Home, Account         string // Dedicated local profile and expected identity for subscription runs.
}

func (r Runner) Close() {
	if r.sdk != nil {
		r.sdk.mu.Lock()
		r.sdk.closed = true
		r.sdk.discard()
		r.sdk.mu.Unlock()
	}
	if r.slot != nil {
		r.slot.mu.Lock()
		defer r.slot.mu.Unlock()
		r.slot.closed = true
		r.slot.discard()
	}
}

type session struct {
	bridge     *agyMCP
	dir, model string
	env, args  []string
	lock       *os.File
}

// A status check and the turn it authorizes use the same private workspace.
// A second runner cannot change the profile between them.
func (r Runner) withSession(model string, f func(session) error) error {
	s, err := r.openSession(model)
	if err != nil {
		return err
	}
	defer s.close()
	return f(s)
}

func (s session) close() {
	_ = os.RemoveAll(filepath.Dir(s.dir))
	if s.lock != nil {
		_ = s.lock.Close()
	}
}

func (r Runner) openSession(model string) (session, error) {
	binary := r.Provider
	if r.Provider == "antigravity" {
		binary = "agy"
	}
	if r.Binary == "" || (!filepath.IsAbs(r.Binary) && r.Binary != binary) {
		return session{}, turn.ErrUnavailable
	}
	var lock *os.File
	var err error
	if r.Home != "" {
		lock, err = clihome.Lock(r.Home)
		if err != nil {
			return session{}, err
		}
	}
	home, err := os.MkdirTemp("", "nora-text-")
	if err != nil {
		if lock != nil {
			lock.Close()
		}
		return session{}, turn.ErrUnavailable
	}
	s := session{dir: filepath.Join(home, "empty"), model: model, lock: lock}
	if os.Mkdir(s.dir, 0700) != nil {
		s.close()
		return session{}, turn.ErrUnavailable
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home, "LANG=en_US.UTF-8"}
	args := []string{"--model", model, "--output-format", "stream-json"}
	switch r.Provider {
	case "antigravity":
		env, args, err = r.agyConfig(home, env, args)
	case "claude":
		env, args, err = r.claudeConfig(home, env, args)
	case "gemini":
		env, args, err = r.geminiConfig(home, env, args)
	default:
		err = turn.ErrInvalid
	}
	if err != nil {
		s.close()
		return session{}, err
	}
	s.env, s.args = clihome.Locale(env), args
	return s, nil
}

func (r Runner) Verify(ctx context.Context) error {
	return r.withSession("", func(s session) error {
		env := slices.DeleteFunc(s.env, func(v string) bool {
			return strings.HasPrefix(v, "ANTHROPIC_API_KEY=") || strings.HasPrefix(v, "GEMINI_API_KEY=") || strings.HasPrefix(v, "GOOGLE_APPLICATION_CREDENTIALS=")
		})
		out, _, _, err := r.output(ctx, s.dir, env, []string{"--version"})
		if err != nil {
			return errors.New("cannot run CLI --version")
		}
		if r.Provider == "antigravity" && strings.TrimSpace(string(out)) != agyVersion {
			return errors.New("unsupported agy version, expected " + agyVersion)
		}
		return nil
	})
}

func (r Runner) check(ctx context.Context, s session, models []string) (account.Snapshot, error) {
	if r.Home == "" {
		return account.Snapshot{}, turn.ErrInvalid
	}
	if r.Provider == "claude" {
		return r.claudeProbe(ctx, s.dir, s.env)
	}
	return r.geminiProbe(ctx, s.dir, s.env, models)
}

func (r Runner) Probe(ctx context.Context, model string, publish func(account.Snapshot)) (account.Snapshot, error) {
	return r.ProbeModels(ctx, []string{model}, publish)
}

func (r Runner) ProbeModels(ctx context.Context, models []string, publish func(account.Snapshot)) (a account.Snapshot, err error) {
	if len(models) == 0 {
		return a, turn.ErrInvalid
	}
	if r.slot != nil {
		r.slot.mu.Lock()
		defer r.slot.mu.Unlock()
		if r.slot.closed {
			return a, turn.ErrUnavailable
		}
		if p := r.slot.p; p != nil && p.current(r) {
			return r.probeAgyProcess(ctx, p, models, publish)
		}
		r.slot.discard()
	}
	err = r.withSession("", func(s session) error {
		var e error
		if r.Provider == "antigravity" {
			a, e = r.agyProbe(ctx, s, models, publish)
		} else {
			a, e = r.check(ctx, s, models)
		}
		return e
	})
	return a, err
}

func (r Runner) Run(ctx context.Context, q turn.Request, emit turn.Emit) error {
	return r.RunObserved(ctx, q, emit, []string{q.Model}, nil)
}

func (r Runner) RunObserved(ctx context.Context, q turn.Request, emit turn.Emit, models []string, publish func(account.Snapshot)) error {
	if emit == nil || q.Effort != "" || (r.Provider == "antigravity" && !strings.HasPrefix(q.Model, "gemini-")) {
		return turn.ErrInvalid
	}
	if r.sdk != nil {
		r.sdk.mu.Lock()
		defer r.sdk.mu.Unlock()
		if r.sdk.closed {
			return turn.ErrUnavailable
		}
		if len(q.Tools) > 0 {
			return r.toolTurn(ctx, q, emit, publish)
		}
		if r.sdk.pending != nil {
			return turn.ErrBusy
		}
		// An unscoped text request may re-enter Run without reuse.
		r.sdk = nil
	}
	if r.slot != nil {
		return r.runAgy(ctx, q, emit)
	}
	input, err := buildTranscript(q)
	if err != nil {
		return err
	}
	return r.withSession(q.Model, func(s session) error {
		if r.Provider == "antigravity" {
			probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := r.agyIdentity(probeCtx, s)
			cancel()
			if err != nil {
				return err
			}
			return r.stream(ctx, s, agyInput(input), emit, nil)
		}
		var observe func([]byte) error
		if r.Home != "" {
			probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			a, err := r.check(probeCtx, s, models)
			cancel()
			if err != nil {
				return err
			}
			if publish != nil {
				publish(a)
			}
			if a.Login != account.Verified || !a.Valid() || a.Blocked() {
				return turn.ErrUnavailable
			}
			signal := claudeSignal
			if r.Provider == "gemini" {
				signal = geminiSignal
			}
			observe = func(line []byte) error {
				before := a
				err := signal(line, &a)
				if publish != nil && (a.Primary != before.Primary || a.Secondary != before.Secondary) {
					a.CheckedAt = time.Now().Unix()
					publish(a)
				}
				return err
			}
		}
		err := r.stream(ctx, s, input, emit, observe)
		// Claude auth status is local. It cannot prove recovery from a remote
		// rejection, unlike an authenticated Codex or Gemini probe.
		if r.Provider == "claude" && (errors.Is(err, account.ErrLogin) || errors.Is(err, account.ErrMismatch)) {
			return errors.Join(err, account.ErrRestartRequired)
		}
		return err
	})
}

func (r Runner) stream(ctx context.Context, s session, input []byte, emit turn.Emit, observe func([]byte) error) error {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := r.command(child, s.dir, s.env, s.args)
	// Start stdin with a JSON object and escape file reference syntax. No
	// untrusted content becomes an option, command line or shell expression.
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return turn.ErrUnavailable
	}
	// A CLI may leave stdout open after its terminal event. Bound the
	// shutdown phase independently of the generation deadline.
	var grace *time.Timer
	finished := func() {
		limit := 2 * time.Second
		if r.Provider == "antigravity" {
			// agy can take several seconds to close its embedded server
			// after SUCCESS. Still require EOF and a clean exit.
			limit = 10 * time.Second
		}
		grace = time.AfterFunc(limit, func() { cancel(); _ = out.Close() })
	}
	if r.Provider == "antigravity" {
		stream := newAgyStream(out, s.model)
		stream.bridge = s.bridge
		err = stream.readOne(emit, finished)
	} else {
		err = readStream(out, r.Provider, emit, observe, finished)
	}
	if err != nil {
		cancel()
	}
	wait := cmd.Wait()
	if grace != nil {
		grace.Stop()
	}
	cleanupGroup(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, turn.ErrToolBlocked) {
		return err
	}
	if r.Provider == "gemini" && r.Home != "" && cmd.ProcessState.ExitCode() == 41 {
		return account.ErrLogin
	}
	if err != nil {
		return err
	}
	if wait != nil {
		return turn.ErrUnavailable
	}
	return nil
}

func readEvents(out io.Reader, provider string, emit turn.Emit, finished func()) error {
	return readStream(out, provider, emit, nil, finished)
}

const maxStreamFrame = 4 << 20

func streamScanner(out io.Reader) (*bufio.Scanner, *io.LimitedReader) {
	limited := &io.LimitedReader{R: out, N: 32 << 20}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 32<<10), maxStreamFrame)
	return scanner, limited
}

func readStream(out io.Reader, provider string, emit turn.Emit, observe func([]byte) error, finished func()) error {
	scanner, limited := streamScanner(out)
	done, seen, failed := false, false, false
	for scanner.Scan() {
		var msg struct {
			Type, Status, Role, Content, Severity string
			ParentTool                            string `json:"parent_tool_use_id"`
			Delta                                 bool
			Failed                                *bool `json:"is_error"`
			Event                                 json.RawMessage
			Subtype                               string
			Usage                                 json.RawMessage
			Stats                                 json.RawMessage
		}
		decodeErr := json.Unmarshal(scanner.Bytes(), &msg)
		// A CLI may print a success frame even after denying a tool itself.
		if msg.ParentTool != "" || msg.Type == "tool_use" || msg.Type == "tool_result" {
			return turn.ErrToolBlocked
		}
		if done || decodeErr != nil {
			return turn.ErrUnavailable
		}
		if provider == "claude" {
			if err := checkClaudeTools(msg.Type, scanner.Bytes()); err != nil {
				return err
			}
		} else if provider == "gemini" && msg.Type == "result" {
			if err := geminiToolStats(msg.Stats); err != nil {
				return err
			}
		}
		if msg.Type == "result" {
			if u := parseResultUsage(provider, msg.Usage, msg.Stats); u != nil {
				if err := emit(turn.Event{Usage: u}); err != nil {
					return err
				}
			}
		}
		if observe != nil && msg.Type != "stream_event" && msg.Type != "message" {
			if err := observe(scanner.Bytes()); err != nil {
				return err
			}
		}
		var delta string
		switch msg.Type {
		case "error":
			if provider != "gemini" {
				return turn.ErrUnavailable
			}
			// Gemini emits recoverable warnings as error events. A fatal
			// event can still be followed by a final usage snapshot.
			failed = failed || msg.Severity != "warning"
		case "result":
			if failed || (provider == "claude" && (msg.Failed == nil || *msg.Failed || msg.Subtype != "success")) || (provider == "gemini" && msg.Status != "success") {
				return turn.ErrUnavailable
			}
			done = true
			if finished != nil {
				finished()
			}
		case "stream_event":
			var event struct {
				Type    string
				Message claudeMessage
				Delta   struct {
					Type, Text string
					StopReason string `json:"stop_reason"`
				}
				Block struct{ Type string } `json:"content_block"`
			}
			if provider != "claude" || json.Unmarshal(msg.Event, &event) != nil {
				return turn.ErrUnavailable
			}
			if claudeToolBlock(event.Block.Type) || claudeToolBlock(event.Delta.Type) || claudeToolBlock(event.Delta.StopReason) {
				return turn.ErrToolBlocked
			}
			if err := event.Message.checkTools(); err != nil {
				return err
			}
			if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" {
				delta = event.Delta.Text
			}
		case "message":
			if provider == "gemini" && msg.Role == "assistant" && msg.Delta {
				delta = msg.Content
			}
		}
		if !failed && delta != "" {
			if err := emit(turn.Event{Delta: delta}); err != nil {
				return err
			}
			seen = true
		}
	}
	if limited.N == 0 || scanner.Err() != nil || !done || !seen {
		return turn.ErrUnavailable
	}
	return nil
}

func parseResultUsage(provider string, usageRaw, statsRaw json.RawMessage) *telemetry.Usage {
	switch provider {
	case "claude":
		return parseClaudeUsage(usageRaw)
	case "gemini":
		return parseGeminiUsage(statsRaw)
	default:
		return nil
	}
}

func parseClaudeUsage(raw json.RawMessage) *telemetry.Usage {
	if len(raw) == 0 {
		return nil
	}
	var src struct {
		Input         *int64 `json:"input_tokens"`
		Output        *int64 `json:"output_tokens"`
		CacheRead     *int64 `json:"cache_read_input_tokens"`
		CacheCreation *int64 `json:"cache_creation_input_tokens"`
	}
	if json.Unmarshal(raw, &src) != nil {
		return nil
	}
	return telemetry.NormalizeUsage(&telemetry.Usage{
		Input:  addNonNeg(src.Input, src.CacheRead, src.CacheCreation),
		Output: src.Output,
		Cached: src.CacheRead,
	}, true)
}

func parseGeminiUsage(raw json.RawMessage) *telemetry.Usage {
	if len(raw) == 0 {
		return nil
	}
	var src struct {
		Input  *int64          `json:"input_tokens"`
		Output *int64          `json:"output_tokens"`
		Total  *int64          `json:"total_tokens"`
		Cached *int64          `json:"cached"`
		Models json.RawMessage `json:"models"`
	}
	if json.Unmarshal(raw, &src) != nil {
		return nil
	}
	// A local error before the first API call produces an empty model
	// map with synthetic zeroes. Only omit that specific placeholder.
	if bytes.Equal(src.Models, []byte("{}")) && zeroOrAbsent(src.Input) && zeroOrAbsent(src.Output) && zeroOrAbsent(src.Total) && zeroOrAbsent(src.Cached) {
		return nil
	}
	return telemetry.NormalizeUsage(&telemetry.Usage{
		Input:  src.Input,
		Output: src.Output,
		Total:  src.Total,
		Cached: src.Cached,
	}, false)
}

func zeroOrAbsent(n *int64) bool { return n == nil || *n == 0 }

func addNonNeg(base *int64, extras ...*int64) *int64 {
	if base == nil || *base < 0 {
		return nil
	}
	sum := *base
	for _, v := range extras {
		if v == nil || *v < 0 {
			continue
		}
		if *v > math.MaxInt64-sum {
			return nil
		}
		sum += *v
	}
	return &sum
}
