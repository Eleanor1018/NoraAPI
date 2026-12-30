package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Runner uses a dedicated, pre-authenticated CODEX_HOME. Reuse is opt-in.
// Never start it with a desktop user's home.
type Runner struct {
	Binary       string
	Account      string
	ExpectedPlan string
	// Only set in integration tests with isolated credentials and a fake upstream.
	offlineArgs []string
	slot        *processSlot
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

func (r Runner) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	c, history, err := prepare(req)
	if err != nil {
		return err
	}
	return r.withProcess(ctx, &req, c, history, func(s *rpc, output []string) error {
		if s.path != nil {
			s.stage = time.Now()
			emit = s.timeFirst(emit)
			s.path.Mode, s.path.Decision = "new", "untracked"
			switch {
			case s.pending != nil:
				s.path.Mode = "tool"
			case r.slot == nil:
				s.path.Fallback = "disabled"
			case !validScope(req.Scope):
				s.path.Fallback = "no_scope"
			}
		}
		if r.slot != nil && validScope(req.Scope) {
			return s.continueTurn(req, c, history, output, emit)
		}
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
	s.started++
	return start.Thread.ID, nil
}

func (s *rpc) appendTurn(id string, req turn.Request, c *catalog, history []json.RawMessage, emit turn.Emit) error {
	// Keep evidence of out-of-order events even for single-use requests.
	// This receipt must not turn an unscoped request into a tool lease.
	if s.receipt == nil {
		s.receipt = &turnReceipt{visible: sha256.New(), noHandoff: true}
		defer func() { s.receipt = nil }()
	}
	if err := s.call("thread/inject_items", object{"threadId": id, "items": history}, nil); err != nil {
		return err
	}
	params := object{"threadId": id, "input": []string{}}
	if req.Effort != "" {
		params["effort"] = req.Effort
	}
	s.beginWait()
	var started struct{ Turn struct{ ID string } }
	if err := s.call("turn/start", params, &started); err != nil {
		return err
	}
	if s.path != nil {
		s.path.StartAckUS = time.Since(s.stage).Microseconds()
	}
	return s.stream(id, started.Turn.ID, c, emit)
}

// This is the App Server stdio dialect: one JSON object per line, no
// jsonrpc field. Only one client request is outstanding at a time.
type rpc struct {
	path       *telemetry.RunnerPath // only attached for the current lease
	stage      time.Time
	started    int
	threads    map[string]checkpoint
	receipt    *turnReceipt
	pending    *pendingTool
	probeReady bool // Current lease verified availability without running a model.
	retire     bool // Do not reuse after interrupted tools or incomplete probes.
	plan       string
	accountID  string // Local comparison only. Never leave the Runner.
	write      *json.Encoder
	scan       *bufio.Scanner
	seq        int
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
			switch m.Method {
			case "error", "turn/completed", "thread/compacted", "item/started", "item/completed", "item/agentMessage/delta", "serverRequest/resolved",
				"item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded", "item/reasoning/textDelta":
				if s.pending != nil {
					return turn.ErrUnavailable
				}
				if s.receipt != nil {
					s.receipt.block("unknown")
				}
			}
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
func (s *rpc) stream(thread, turnID string, c *catalog, emit turn.Emit) error {
	receipt := s.receipt
	if receipt == nil {
		receipt = &turnReceipt{}
	}
	receipt.turnID = turnID
	var final finalMessage
	for {
		m, err := s.next()
		if err != nil {
			return err
		}
		var p struct {
			ThreadID, TurnID, Delta, CallID, Tool, Namespace string
			Arguments                                        json.RawMessage
			Turn                                             struct {
				ID, Status string
				Error      *struct {
					CodexErrorInfo json.RawMessage
					Message        string
				}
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
			eventTurn := p.TurnID
			if m.Method == "turn/completed" {
				eventTurn = p.Turn.ID
			}
			if turnID != "" && turnID != eventTurn {
				return turn.ErrUnavailable
			}
		case "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded", "item/reasoning/textDelta":
			receipt.reasoningDelta(thread, m.Params)
			continue
		case "error":
			receipt.block("unknown")
			var event struct {
				ThreadID  string
				WillRetry *bool
				Error     struct{ CodexErrorInfo json.RawMessage }
			}
			if json.Unmarshal(m.Params, &event) == nil && event.ThreadID == thread && event.WillRetry != nil && !*event.WillRetry && unauthorized(event.Error.CodexErrorInfo) {
				return errLogin
			}
			continue
		case "item/started", "item/completed":
			completed := m.Method == "item/completed"
			item := receipt.observe(thread, m.Params, completed)
			final.observe(item, completed)
			if !completed && turnID != "" && item.TurnID == turnID && item.Item.ID != "" {
				s.markFirstEvent(item.Item.Type)
			}
			continue
		case "thread/compacted":
			receipt.block("compaction")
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
				final = finalMessage{emitted: true}
				if s.receipt != nil {
					if s.receipt.reasoningID != "" {
						s.receipt.block("reasoning")
					}
					s.receipt.messageStarted = true
					_, _ = io.WriteString(s.receipt.visible, p.Delta)
				}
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
			if s.receipt != nil && s.receipt.repeated(p.CallID) {
				// Never dispatch a tool the client already answered in this turn.
				return turn.ErrUnavailable
			}
			if s.receipt != nil && s.receipt.mayWait(p.TurnID, p.CallID, p.Tool, p.Arguments, p.Namespace == "" && exactWrapper(*event.Call, p.Arguments)) {
				var id *int64
				if json.Unmarshal(m.ID, &id) == nil && id != nil && *id >= 0 {
					s.pending = s.receipt.handoff(*id, thread, *event.Call)
					return emit(event)
				}
			}
			s.retire = true
			// No tool runs here. The next HTTP request supplies the result in history.
			_ = s.write.Encode(object{"id": s.seq + 1, "method": "turn/interrupt", "params": object{"threadId": thread, "turnId": p.TurnID}})
			return emit(event)
		case "turn/completed":
			if p.Turn.Status == "completed" {
				if p.Turn.Error != nil {
					final.unsafe = true
				}
				return final.finish(s, receipt, emit)
			}
			if p.Turn.Error == nil {
				return turn.ErrUnavailable
			}
			if unauthorized(p.Turn.Error.CodexErrorInfo) {
				return errLogin
			}
			// Only a matching failed turn may change future admission. Do
			// not infer model access from an HTTP status, a retry notice,
			// the model list or arbitrary text in a provider error.
			if p.Turn.Status == "failed" && turnID != "" && c != nil && c.model != "" {
				e := p.Turn.Error
				switch string(e.CodexErrorInfo) {
				case `"modelNotFound"`:
					return turn.ErrModelDenied
				case `"badRequest"`:
					if e.Message == "The '"+c.model+"' model is not supported when using Codex with a ChatGPT account." {
						return turn.ErrModelDenied
					}
				}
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
