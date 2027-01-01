package textcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// One private, short-lived MCP endpoint per job. The CLI supplies the
// original model call ID via PreToolUse, not via its JSON-RPC request ID.
type agyMCP struct {
	tools       []clientTool
	token, host string
	exchange    func(turn.Call) (string, error)
	releaseHook func() error

	mu                  sync.Mutex
	conversation        string
	pending             turn.Call
	dispatched, blocked bool
	steps               []agyStep
	confirmed           int
	receipt             chan struct{}
}

// The stdout stream and local MCP endpoint run independently. Keep a
// bounded receipt per step until stdout has verified the ordered results.
// Neither arguments nor outputs need to remain in the receipt list.
type agyStep struct {
	id           string
	index        int
	call, output [sha256.Size]byte
	returned     bool
}

type agyArguments struct {
	ServerName, ToolName string
	Arguments            json.RawMessage
}

func argsOrEmpty(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}"
	}
	return string(raw)
}

func (m *agyMCP) authorize(raw []byte) bool {
	var hook struct {
		ConversationID, RootConversationID, HookEventName string
		StepIdx                                           int
		ToolCall                                          struct {
			ID, Name string
			Args     agyArguments
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blocked || len(m.steps) >= turn.MaxAgyCalls || json.Unmarshal(raw, &hook) != nil ||
		(m.conversation != "" && m.conversation != hook.ConversationID) ||
		hook.HookEventName != "PreToolUse" || hook.ConversationID == "" ||
		hook.ConversationID != hook.RootConversationID || hook.StepIdx <= 0 ||
		hook.ToolCall.Name != "call_mcp_tool" || !sdkCallID.MatchString(hook.ToolCall.ID) ||
		hook.ToolCall.Args.ServerName != "nora" || !slices.ContainsFunc(m.tools, func(t clientTool) bool { return t.Name == hook.ToolCall.Args.ToolName }) {
		m.blocked = true
		return false
	}
	call := turn.Call{ID: hook.ToolCall.ID, Name: hook.ToolCall.Args.ToolName, Arguments: argsOrEmpty(hook.ToolCall.Args.Arguments)}
	digest, err := callDigest(call)
	if err != nil || slices.ContainsFunc(m.steps, func(s agyStep) bool {
		// agy may serialize a model's parallel batch. Two independent
		// invocations have an intervening model step, even with no text.
		return !s.returned || hook.StepIdx-s.index < 2 || s.id == call.ID
	}) {
		m.blocked = true
		return false
	}
	m.conversation, m.pending, m.dispatched = hook.ConversationID, call, false
	m.steps = append(m.steps, agyStep{id: call.ID, index: hook.StepIdx, call: digest})
	return true
}

func (m *agyMCP) take(ctx context.Context, name, conversation string, args json.RawMessage) (turn.Call, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	digest, err := callDigest(turn.Call{ID: m.pending.ID, Name: name, Arguments: argsOrEmpty(args)})
	if err != nil || m.blocked || m.dispatched || len(m.steps) == 0 || conversation != m.conversation || digest != m.steps[len(m.steps)-1].call {
		m.blocked = true
		return turn.Call{}, false
	}
	m.dispatched = true
	// The CLI can start the next RPC before the stdout reader has verified
	// its previous DONE event. Reserve this RPC but withhold the client call.
	if receipt := m.receipt; receipt != nil {
		m.mu.Unlock()
		verified := false
		select {
		case <-receipt:
			verified = true
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
		m.mu.Lock()
		if !verified {
			m.blocked = true
		}
	}
	if ctx.Err() != nil || m.blocked || m.confirmed != len(m.steps)-1 {
		m.blocked = true
		return turn.Call{}, false
	}
	return m.pending, true
}

func (m *agyMCP) complete(value string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blocked || !m.dispatched || m.pending.ID == "" || (m.releaseHook != nil && m.releaseHook() != nil) {
		m.blocked = true
		return false
	}
	step := &m.steps[len(m.steps)-1]
	m.receipt = make(chan struct{})
	step.output, step.returned = sha256.Sum256([]byte(value)), true
	m.pending = turn.Call{}
	return true
}

// agy negotiates the streamable HTTP JSON subset. No browser clients,
// redirects, arbitrary routes, notifications carrying results, or batches.
func (m *agyMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != m.host || len(r.Header.Values("Origin")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/mcp" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Nora-Session")), []byte(m.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var rpc struct {
		JSONRPC, Method string
		ID              *int64
		Params          struct {
			Name, ProtocolVersion string
			Arguments             json.RawMessage
			Meta                  struct {
				Conversation string `json:"antigravity.google/conversation_id"`
			} `json:"_meta"`
		}
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil || json.Unmarshal(raw, &rpc) != nil || rpc.JSONRPC != "2.0" {
		w.WriteHeader(400)
		return
	}
	if rpc.ID == nil {
		if strings.HasPrefix(rpc.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
		} else {
			w.WriteHeader(400)
		}
		return
	}
	res := map[string]any{"jsonrpc": "2.0", "id": *rpc.ID}
	switch rpc.Method {
	case "initialize":
		res["result"] = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tools": struct{}{}}, "serverInfo": map[string]string{"name": "nora", "version": "1.0"}}
	case "tools/list":
		res["result"] = map[string]any{"tools": m.tools}
	case "tools/call":
		c, ok := m.take(r.Context(), rpc.Params.Name, rpc.Params.Meta.Conversation, rpc.Params.Arguments)
		if !ok {
			w.WriteHeader(400)
			return
		}
		value, err := m.exchange(c)
		if err != nil || r.Context().Err() != nil || !m.complete(value) {
			w.WriteHeader(503)
			return
		}
		res["result"] = map[string]any{"content": []map[string]string{{"type": "text", "text": value}}}
	default:
		res["error"] = map[string]any{"code": -32601, "message": "Method not found"}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

func (m *agyMCP) configure(s *session) error {
	dir := filepath.Join(filepath.Dir(s.dir), ".gemini", "config")
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"nora": map[string]any{
		"disabled": false, "serverUrl": "http://" + m.host + "/mcp", "headers": map[string]string{"X-Nora-Session": m.token},
	}}})
	// Only a validated name is interpolated in policy. The schema is MCP data,
	// never a command, agent front matter or a configuration fragment.
	if len(m.tools) == 0 || len(m.tools) > turn.MaxAgyTools {
		return turn.ErrInvalid
	}
	var allow []string
	for _, t := range m.tools {
		if !sdkToolName.MatchString(t.Name) || strings.Contains(t.Name, "__") {
			return turn.ErrInvalid
		}
		allow = append(allow, "mcp(nora/"+t.Name+")")
	}
	decl, err := json.Marshal(m.tools)
	if err != nil {
		return turn.ErrInvalid
	}
	agent := strings.Replace(agyAgent, "Answer with text only", "Answer with an optional client function", 1)
	instructions := fmt.Sprintf("Use only the declared client functions. For each call use call_mcp_tool with ServerName nora, ToolName equal to the function name, and Arguments as a JSON object. "+
		"Call one function at a time. Wait for its actual result before continuing. Make at most %d calls in total, then answer with the results available. Function declarations: %s",
		turn.MaxAgyCalls, bytes.ReplaceAll(decl, []byte("@"), []byte(`\u0040`)))
	agent = strings.Replace(agent, "Do not call tools.", instructions, 1)
	for name, data := range map[string][]byte{"mcp_config.json": cfg, "agents/nora.md": []byte(agent), "hooks.json": []byte(agyToolHooks)} {
		if os.WriteFile(filepath.Join(dir, name), data, 0600) != nil {
			return turn.ErrUnavailable
		}
	}
	i := slices.Index(s.args, "--settings")
	if i < 0 || i+1 >= len(s.args) {
		return turn.ErrUnavailable
	}
	s.args = slices.Clone(s.args)
	allowed, _ := json.Marshal(allow)
	s.args[i+1] = `{"allowNonWorkspaceAccess":false,"toolPermission":"request-review","permissions":{"allow":` + string(allowed) + `,"deny":["read_file(*)","write_file(*)","read_url(*)","execute_url(*)","command(*)"]}}`
	return nil
}

func (m *agyMCP) start(ctx context.Context, s *session) (func(), error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	m.host, m.token = listener.Addr().String(), rand.Text()+rand.Text()
	if err = m.configure(s); err != nil {
		listener.Close()
		return nil, err
	}
	stop, err := m.startHook(filepath.Dir(s.dir))
	if err != nil {
		listener.Close()
		return nil, err
	}
	server := &http.Server{Handler: m, ReadTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10, BaseContext: func(net.Listener) context.Context { return ctx }}
	go server.Serve(listener)
	return func() { server.Close(); stop() }, nil
}

func (m *agyMCP) confirm(conversation string, step int, params agyArguments, output string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.receipt == nil {
		m.blocked = true
		return false
	}
	close(m.receipt)
	m.receipt = nil
	if m.blocked || m.conversation != conversation || params.ServerName != "nora" {
		m.blocked = true
		return false
	}
	expected := m.steps[m.confirmed]
	digest, err := callDigest(turn.Call{ID: expected.id, Name: params.ToolName, Arguments: argsOrEmpty(params.Arguments)})
	if err != nil || !expected.returned || expected.index != step || expected.call != digest || expected.output != sha256.Sum256([]byte(output)) {
		m.blocked = true
		return false
	}
	m.confirmed++
	return true
}

func (m *agyMCP) validEnd(done bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.blocked && m.confirmed == len(m.steps) && done == (m.confirmed > 0)
}

func (r Runner) runAgyTool(ctx context.Context, s session, input []byte, tools []clientTool, job *toolJob) error {
	if job.agy == nil || !job.agy.current(r) || s.lock == nil {
		return turn.ErrUnavailable
	}
	s.bridge = &agyMCP{tools: tools, exchange: job.exchange}
	stop, err := s.bridge.start(ctx, &s)
	if err != nil {
		return err
	}
	defer stop()
	return r.stream(ctx, s, agyInput(input), job.send, nil)
}
