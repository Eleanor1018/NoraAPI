package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Runner runs one CLI process per request. Only a dedicated, pre-authenticated
// CODEX_HOME persists in this worker. Never start it with a desktop user's home.
type Runner struct {
	Binary       string
	Account      string
	ExpectedPlan string
	// Only set in integration tests with isolated credentials and a fake upstream.
	offlineArgs []string
}

// Verify fails closed for older CLIs that could silently ignore isolation flags.
func (r Runner) Verify(ctx context.Context) error {
	lock, err := lockHome()
	if err != nil {
		return err
	}
	lock.Close()
	dir, err := os.MkdirTemp("", "nora-schema-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cmd := r.command(ctx, dir, "app-server", "generate-json-schema", "--experimental", "--out", dir)
	if err = cmd.Run(); err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "v2", "ThreadStartParams.json"))
	if err != nil {
		return err
	}
	var schema struct{ Properties map[string]json.RawMessage }
	if json.Unmarshal(raw, &schema) != nil || schema.Properties["isolatedDynamicTools"] == nil {
		return errors.New("codex CLI lacks isolatedDynamicTools")
	}
	if _, err = os.Stat(filepath.Join(dir, "v2", "ThreadInjectItemsParams.json")); err != nil {
		return err
	}
	return r.withServer(ctx, func(*rpc) error { return nil })
}

func cliEnv() []string {
	var env []string
	for _, key := range []string{"PATH", "CODEX_HOME", "TMPDIR", "LANG", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	return env
}

func (r Runner) withServer(ctx context.Context, fn func(*rpc) error) error {
	lock, err := lockHome()
	if err != nil {
		return turn.ErrUnavailable
	}
	defer lock.Close()
	dir, err := os.MkdirTemp("", "nora-turn-")
	if err != nil {
		return turn.ErrUnavailable
	}
	defer os.RemoveAll(dir)
	args := []string{"app-server", "--stdio", "--disable", "plugins", "--disable", "apps", "--disable", "hooks", "-c", "check_for_update_on_startup=false", "-c", `cli_auth_credentials_store="file"`, "-c", `model_provider="openai"`}
	cmd := r.command(ctx, dir, append(args, r.offlineArgs...)...)
	if len(r.offlineArgs) > 0 {
		cmd.Env = append(cmd.Env, "OPENAI_API_KEY=offline-placeholder")
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return turn.ErrUnavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return turn.ErrUnavailable
	}
	if cmd.Start() != nil {
		return turn.ErrUnavailable
	}
	defer func() {
		// Give the official CLI a chance to flush its own state. Context
		// cancellation still terminates the entire process group immediately.
		_ = in.Close()
		kill := time.AfterFunc(2*time.Second, func() { _ = cmd.Cancel() })
		_, _ = io.Copy(io.Discard, out)
		_ = cmd.Wait()
		kill.Stop()
	}()
	s := newRPC(in, out)
	if err = s.initialize(); err != nil {
		return err
	}
	if len(r.offlineArgs) == 0 {
		if err := s.verifyAccount(r.Account, r.ExpectedPlan); err != nil {
			return err
		}
	}
	return fn(s)
}

func (r Runner) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	c, history, err := prepare(req)
	if err != nil {
		return err
	}
	return r.withServer(ctx, func(s *rpc) error {
		return s.runTurn(req, c, history, emit)
	})
}

func (s *rpc) runTurn(req turn.Request, c *catalog, history []json.RawMessage, emit turn.Emit) error {
	id, err := s.startThread(req, c)
	if err != nil {
		return err
	}
	return s.appendTurn(id, req, c, history, emit)
}

func (s *rpc) startThread(req turn.Request, c *catalog) (string, error) {
	var start struct {
		Model  string
		Thread struct{ ID string }
	}
	err := s.call("thread/start", object{
		"model": req.Model, "allowProviderModelFallback": false,
		"ephemeral": true, "isolatedDynamicTools": true,
		"baseInstructions": req.Instructions, "developerInstructions": "",
		"environments": []string{}, "selectedCapabilityRoots": []string{}, "dynamicTools": c.functions,
	}, &start)
	if err != nil {
		return "", err
	}
	// Do not hand conversation history to an unexpected model.
	if start.Thread.ID == "" || start.Model != req.Model {
		return "", turn.ErrUnavailable
	}
	return start.Thread.ID, nil
}

func (s *rpc) appendTurn(id string, req turn.Request, c *catalog, history []json.RawMessage, emit turn.Emit) error {
	if err := s.call("thread/inject_items", object{"threadId": id, "items": history}, nil); err != nil {
		return err
	}
	params := object{"threadId": id, "input": []string{}}
	if req.Effort != "" {
		params["effort"] = req.Effort
	}
	if err := s.call("turn/start", params, nil); err != nil {
		return err
	}
	return s.stream(id, c, emit)
}

// This is the App Server stdio dialect: one JSON object per line, no
// jsonrpc field. Only one client request is outstanding at a time.
type rpc struct {
	plan      string
	accountID string // Local comparison only. Never leave the Runner.
	write     *json.Encoder
	scan      *bufio.Scanner
	seq       int
}
type message struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  json.RawMessage
}

func newRPC(w io.Writer, r io.Reader) *rpc {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 32<<10), 16<<20)
	return &rpc{write: json.NewEncoder(w), scan: scan}
}
func (s *rpc) initialize() error {
	if err := s.call("initialize", object{
		"clientInfo":   object{"name": "noraapi", "version": "0.1.0"},
		"capabilities": object{"experimentalApi": true},
	}, nil); err != nil {
		return err
	}
	return s.write.Encode(object{"method": "initialized", "params": object{}})
}
func (s *rpc) next() (message, error) {
	var m message
	if !s.scan.Scan() || json.Unmarshal(s.scan.Bytes(), &m) != nil {
		return m, turn.ErrUnavailable
	}
	return m, nil
}
func (s *rpc) call(method string, params object, result any) error {
	s.seq++
	if s.write.Encode(object{"method": method, "id": s.seq, "params": params}) != nil {
		return turn.ErrUnavailable
	}
	for {
		m, err := s.next()
		if err != nil {
			return err
		}
		if m.ID == nil {
			continue
		}
		var id int
		if m.Method != "" || json.Unmarshal(m.ID, &id) != nil || id != s.seq {
			return turn.ErrUnavailable
		}
		if m.Error != nil {
			if rpcUnauthorized(m.Error) {
				return errLogin
			}
			if method == "thread/inject_items" || method == "turn/start" {
				return turn.ErrInvalid
			}
			return turn.ErrUnavailable
		}
		if result != nil && json.Unmarshal(m.Result, result) != nil {
			return turn.ErrUnavailable
		}
		return nil
	}
}
func (s *rpc) stream(thread string, c *catalog, emit turn.Emit) error {
	for {
		m, err := s.next()
		if err != nil {
			return err
		}
		var p struct {
			ThreadID, TurnID, Delta, CallID, Tool string
			Arguments                             json.RawMessage
			Turn                                  struct {
				Status string
				Error  struct{ CodexErrorInfo json.RawMessage }
			}
		}
		if m.Method != "item/tool/call" && m.ID != nil {
			return turn.ErrUnavailable
		}
		switch m.Method {
		case "item/agentMessage/delta", "item/tool/call", "turn/completed":
			if json.Unmarshal(m.Params, &p) != nil || p.ThreadID != thread {
				return turn.ErrUnavailable
			}
		case "error":
			var event struct {
				ThreadID  string
				WillRetry *bool
				Error     struct{ CodexErrorInfo json.RawMessage }
			}
			if json.Unmarshal(m.Params, &event) == nil && event.ThreadID == thread && event.WillRetry != nil && !*event.WillRetry && unauthorized(event.Error.CodexErrorInfo) {
				return errLogin
			}
			continue
		case "thread/tokenUsage/updated":
			var u struct {
				ThreadID   string `json:"threadId"`
				TokenUsage struct {
					Last *tokenBreakdown `json:"last"`
				} `json:"tokenUsage"`
			}
			if json.Unmarshal(m.Params, &u) == nil && u.ThreadID == thread {
				if usage := parseTokenUsage(u.TokenUsage.Last); usage != nil {
					if err := emit(turn.Event{Usage: usage}); err != nil {
						return err
					}
				}
			}
			continue
		default:
			continue
		}
		switch m.Method {
		case "item/agentMessage/delta":
			if p.Delta != "" {
				if err := emit(turn.Event{Delta: p.Delta}); err != nil {
					return err
				}
			}
		case "item/tool/call":
			if m.ID == nil || p.TurnID == "" {
				return turn.ErrUnavailable
			}
			event, err := c.resolve(p.Tool, p.CallID, p.Arguments)
			if err != nil {
				return err
			}
			// No tool runs here. The next HTTP request supplies the result in history.
			_ = s.write.Encode(object{"id": s.seq + 1, "method": "turn/interrupt", "params": object{"threadId": thread, "turnId": p.TurnID}})
			return emit(event)
		case "turn/completed":
			if p.Turn.Status == "completed" {
				return nil
			}
			if unauthorized(p.Turn.Error.CodexErrorInfo) {
				return errLogin
			}
			switch string(p.Turn.Error.CodexErrorInfo) {
			case `"usageLimitExceeded"`, `"organizationSpendLimitExceeded"`, `"projectSpendLimitExceeded"`:
				return turn.ErrQuota
			case `"contextWindowExceeded"`:
				return turn.ErrInvalid
			}
			return turn.ErrUnavailable
		}
	}
}

type tokenBreakdown struct {
	InputTokens       *int64 `json:"inputTokens"`
	OutputTokens      *int64 `json:"outputTokens"`
	TotalTokens       *int64 `json:"totalTokens"`
	CachedInputTokens *int64 `json:"cachedInputTokens"`
}

func parseTokenUsage(raw *tokenBreakdown) *telemetry.Usage {
	if raw == nil {
		return nil
	}
	return telemetry.NormalizeUsage(&telemetry.Usage{
		Input:  raw.InputTokens,
		Output: raw.OutputTokens,
		Total:  raw.TotalTokens,
		Cached: raw.CachedInputTokens,
	}, true)
}
