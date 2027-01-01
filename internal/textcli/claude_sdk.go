package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// runClaudeSDK is entered only after subscription identity verification under
// the profile lock. All standard Claude isolation flags in s.args stay active.
// exchange owns client authorization and must stop when ctx is canceled.
func (r Runner) runClaudeSDK(ctx context.Context, s session, input []byte, tools []json.RawMessage, emit turn.Emit, exchange func(turn.Call) (string, error), observe func([]byte) error) error {
	tool, err := clientToolDeclaration(tools)
	if err != nil {
		return err
	}
	if r.Provider != "claude" || r.Key != "" || r.Home == "" || r.Account == "" ||
		s.lock == nil || emit == nil || exchange == nil || observe == nil {
		return turn.ErrUnavailable
	}
	versionCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	out, _, _, err := r.output(versionCtx, s.dir, s.env, []string{"--version"})
	stop()
	if err != nil || strings.TrimSpace(string(out)) != claudeSDKVersion+" (Claude Code)" {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return turn.ErrUnavailable
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append(slices.Clone(s.args), "--input-format", "stream-json", "--permission-prompts", "none", "--allowedTools", tool.wireName())
	cmd := r.command(child, s.dir, s.env, args)
	in, err := cmd.StdinPipe()
	if err != nil {
		return turn.ErrUnavailable
	}
	defer in.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return turn.ErrUnavailable
	}
	defer stdout.Close()
	if cmd.Start() != nil {
		return turn.ErrUnavailable
	}
	interrupt := context.AfterFunc(child, func() { _ = stdout.Close(); _ = in.Close() })
	defer interrupt()
	h := claudeSDK{
		mcp:   claudeMCP{in: json.NewEncoder(in), tool: tool},
		model: s.model, emit: emit, exchange: exchange, observe: observe,
	}
	var grace *time.Timer
	err = h.read(child, stdout, input, func() {
		_ = in.Close()
		grace = time.AfterFunc(2*time.Second, cancel)
	})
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
	if err != nil {
		return err
	}
	if wait != nil || child.Err() != nil {
		return turn.ErrUnavailable
	}
	return nil
}

type claudeSDK struct {
	mcp            claudeMCP
	model, session string
	emit           turn.Emit
	exchange       func(turn.Call) (string, error)
	observe        func([]byte) error

	ack, submitted, initialized, done bool
	stream                            claudeSDKStream
	replied, confirmed                bool
	output                            string
}

type claudeSDKFrame struct {
	Type, Subtype string
	Session       string `json:"session_id"`
	Parent        string `json:"parent_tool_use_id"`
	MessageID     string `json:"api_message_id"`
	RequestID     string `json:"request_id"`
	Request       claudeControl
	Response      struct {
		Subtype string
		ID      string `json:"request_id"`
	}
	Event, Message json.RawMessage
	Failed         *bool  `json:"is_error"`
	StopReason     string `json:"stop_reason"`
	Usage          json.RawMessage
}

func (h *claudeSDK) read(ctx context.Context, stdout io.Reader, input []byte, finished func()) error {
	if err := h.mcp.initialize(); err != nil {
		return err
	}
	scanner, limited := streamScanner(stdout)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if h.done {
			return turn.ErrUnavailable
		}
		if err := h.frame(scanner.Bytes()); err != nil {
			return err
		}
		if h.done {
			finished()
		}
		if h.ack && len(h.mcp.ids) == 3 && !h.submitted {
			h.submitted = true
			if err := h.mcp.write(map[string]any{"type": "user", "message": message{"user", string(input)}}); err != nil {
				return err
			}
		}
		// tools/call can arrive before message_stop. Wait for both, so a
		// second block, mismatched arguments or a truncated turn cannot
		// cause an irreversible client action.
		if h.mcp.call != nil && h.stream.closed && !h.replied {
			if err := h.handoff(ctx); err != nil {
				return err
			}
		}
	}
	if limited.N == 0 || scanner.Err() != nil || !h.done {
		return turn.ErrUnavailable
	}
	return nil
}

func (h *claudeSDK) frame(line []byte) error {
	var f claudeSDKFrame
	if json.Unmarshal(line, &f) != nil {
		return turn.ErrUnavailable
	}
	if f.Parent != "" || claudeToolBlock(f.Type) {
		return turn.ErrToolBlocked
	}
	if f.Type != "stream_event" {
		if err := h.observe(line); err != nil {
			return err
		}
	}
	switch f.Type {
	case "control_response":
		if h.ack || f.Response.ID != "nora-init" || f.Response.Subtype != "success" {
			return turn.ErrToolBlocked
		}
		h.ack = true
		return nil
	case "control_request":
		if f.Request.Message.Method == "tools/call" && (!h.initialized || h.stream.call == nil) {
			return turn.ErrToolBlocked
		}
		return h.mcp.control(f.RequestID, f.Request)
	case "system":
		if f.Subtype == "init" {
			return h.init(f.Session, line)
		}
		if err := checkClaudeTools(f.Type, line); err != nil {
			return err
		}
		if f.Subtype == "ui_invalidate" || f.Subtype == "status" {
			return nil
		}
		return turn.ErrUnavailable
	case "rate_limit_event":
		return nil
	}
	if !h.initialized || h.session != f.Session {
		return turn.ErrUnavailable
	}
	switch f.Type {
	case "stream_event":
		var e claudeSDKEvent
		if json.Unmarshal(f.Event, &e) != nil {
			return turn.ErrUnavailable
		}
		if e.Type == "message_start" && h.stream.closed {
			if !h.confirmed || f.MessageID == h.stream.id || h.stream.call == nil {
				return turn.ErrToolBlocked
			}
			h.stream = claudeSDKStream{}
		}
		return h.stream.event(f.MessageID, e, h)
	case "assistant":
		return h.stream.assistant(f.Message, h)
	case "user":
		return h.confirm(f.Message)
	case "result":
		if err := checkClaudeTools(f.Type, line); err != nil {
			return err
		}
		if u := parseClaudeUsage(f.Usage); u != nil {
			if err := h.emit(turn.Event{Usage: u}); err != nil {
				return err
			}
		}
		if f.Failed == nil || *f.Failed || f.Subtype != "success" || f.StopReason != "end_turn" ||
			!h.stream.closed || !h.stream.text || h.replied != h.confirmed {
			return turn.ErrUnavailable
		}
		h.done = true
		return nil
	default:
		return turn.ErrUnavailable
	}
}

func (h *claudeSDK) init(session string, line []byte) error {
	var init struct {
		Model, PermissionMode string
		Version               string `json:"claude_code_version"`
		Tools                 []string
		Servers               []struct{ Name, Status, Source string } `json:"mcp_servers"`
	}
	if json.Unmarshal(line, &init) != nil || h.initialized || !h.submitted || session == "" ||
		init.Model != h.model || init.Version != claudeSDKVersion {
		return turn.ErrUnavailable
	}
	if init.PermissionMode != "dontAsk" || len(init.Tools) != 1 || init.Tools[0] != h.mcp.tool.wireName() ||
		len(init.Servers) != 1 || init.Servers[0].Name != claudeSDKHost || init.Servers[0].Source != "sdk" || init.Servers[0].Status != "connected" {
		return turn.ErrToolBlocked
	}
	h.session, h.initialized = session, true
	return nil
}

func (h *claudeSDK) handoff(ctx context.Context) error {
	if h.mcp.call == nil || h.stream.call == nil || *h.stream.call != *h.mcp.call {
		return turn.ErrToolBlocked
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	output, err := h.exchange(*h.mcp.call)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if output == "" || len(output) > ClaudeSDKMaxOutput || !utf8.ValidString(output) {
		return turn.ErrInvalid
	}
	h.output, h.replied = output, true
	return h.mcp.respond(h.mcp.callRequest, 2, map[string]any{"content": []messageText{{"text", output}}})
}

type messageText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (h *claudeSDK) confirm(raw []byte) error {
	var user struct {
		Role    string
		Content []struct {
			Type    string
			ID      string `json:"tool_use_id"`
			Error   bool   `json:"is_error"`
			Content []messageText
		}
	}
	if !h.replied || h.confirmed || json.Unmarshal(raw, &user) != nil || user.Role != "user" || len(user.Content) != 1 {
		return turn.ErrToolBlocked
	}
	b := user.Content[0]
	if b.Type != "tool_result" || b.ID != h.mcp.call.ID || b.Error || len(b.Content) != 1 || b.Content[0] != (messageText{"text", h.output}) {
		return turn.ErrToolBlocked
	}
	h.output, h.confirmed = "", true
	return nil
}

// Each partial block must agree with its complete assistant message. Only
// text deltas are emitted. Reasoning bodies are never read or retained.
type claudeSDKStream struct {
	id, block, reason      string
	index                  int
	complete, closed, text bool
	call                   *turn.Call
	args                   bytes.Buffer
}

type claudeSDKBlock struct {
	Type, ID, Name string
	Input          json.RawMessage
}

type claudeSDKEvent struct {
	Type    string
	Index   *int
	Message struct {
		ID, Model, Role string
		Content         []json.RawMessage
	}
	Block claudeSDKBlock `json:"content_block"`
	Delta struct {
		Type, Text  string
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	}
}

func (s *claudeSDKStream) event(id string, e claudeSDKEvent, h *claudeSDK) error {
	if e.Type == "message_start" {
		if s.id != "" || id == "" || id != e.Message.ID || e.Message.Role != "assistant" ||
			e.Message.Model != h.model || len(e.Message.Content) != 0 {
			return turn.ErrUnavailable
		}
		s.id = id
		return nil
	}
	if s.id == "" || s.id != id || s.closed || (strings.HasPrefix(e.Type, "content_block_") && (e.Index == nil || *e.Index != s.index)) {
		return turn.ErrToolBlocked
	}
	switch e.Type {
	case "content_block_start":
		if s.reason != "" || s.block != "" || s.call != nil {
			return turn.ErrToolBlocked
		}
		switch e.Block.Type {
		case "tool_use":
			if s.text || h.replied || e.Block.Name != h.mcp.tool.wireName() || !sdkCallID.MatchString(e.Block.ID) ||
				string(e.Block.Input) != "{}" {
				return turn.ErrToolBlocked
			}
			s.call = &turn.Call{ID: e.Block.ID, Name: h.mcp.tool.Name}
		case "text", "thinking", "redacted_thinking":
		default:
			return turn.ErrToolBlocked
		}
		s.block = e.Block.Type
	case "content_block_delta":
		if s.complete {
			return turn.ErrToolBlocked
		}
		switch {
		case s.block == "tool_use" && e.Delta.Type == "input_json_delta":
			if s.args.Len()+len(e.Delta.PartialJSON) > maxStreamFrame {
				return turn.ErrToolBlocked
			}
			s.args.WriteString(e.Delta.PartialJSON)
		case s.block == "text" && e.Delta.Type == "text_delta":
			if e.Delta.Text != "" {
				s.text = true
				return h.emit(turn.Event{Delta: e.Delta.Text})
			}
		case s.block == "thinking" && (e.Delta.Type == "thinking_delta" || e.Delta.Type == "signature_delta"):
		default:
			return turn.ErrToolBlocked
		}
	case "content_block_stop":
		if s.block == "" || !s.complete {
			return turn.ErrToolBlocked
		}
		s.index++
		s.block, s.complete = "", false
	case "message_delta":
		if s.call != nil || claudeToolBlock(e.Delta.StopReason) {
			if s.reason != "" || s.block != "" || s.call == nil || e.Delta.StopReason != "tool_use" {
				return turn.ErrToolBlocked
			}
		} else if s.reason != "" || s.block != "" || !s.text || e.Delta.StopReason != "end_turn" {
			return turn.ErrUnavailable
		}
		s.reason = e.Delta.StopReason
	case "message_stop":
		if s.reason == "" {
			return turn.ErrUnavailable
		}
		s.closed = true
	default:
		return turn.ErrUnavailable
	}
	return nil
}

func (s *claudeSDKStream) assistant(raw []byte, h *claudeSDK) error {
	var msg struct {
		Role, Model, ID string
		Content         []claudeSDKBlock
	}
	if s.block == "" || s.complete || json.Unmarshal(raw, &msg) != nil || msg.ID != s.id || msg.Model != h.model ||
		msg.Role != "assistant" || len(msg.Content) != 1 || msg.Content[0].Type != s.block {
		return turn.ErrToolBlocked
	}
	if b := msg.Content[0]; s.call != nil {
		if s.args.Len() == 0 {
			s.args.WriteString("{}")
		}
		var compact bytes.Buffer
		if b.ID != s.call.ID || b.Name != h.mcp.tool.wireName() || json.Compact(&compact, s.args.Bytes()) != nil ||
			!bytes.Equal(compact.Bytes(), b.Input) {
			return turn.ErrToolBlocked
		}
		s.call.Arguments = string(b.Input)
	}
	s.complete = true
	return nil
}
