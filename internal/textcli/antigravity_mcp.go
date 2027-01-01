package textcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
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
	tool                          clientTool
	token, host                   string
	exchange                      func(turn.Call) (string, error)
	mu                            sync.Mutex
	conversation                  string
	call                          turn.Call
	step                          int
	dispatched, returned, blocked bool
	output                        string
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
	if m.blocked || m.call.ID != "" || json.Unmarshal(raw, &hook) != nil ||
		hook.HookEventName != "PreToolUse" || hook.ConversationID == "" ||
		hook.ConversationID != hook.RootConversationID || hook.StepIdx <= 0 ||
		hook.ToolCall.Name != "call_mcp_tool" || !sdkCallID.MatchString(hook.ToolCall.ID) ||
		hook.ToolCall.Args.ServerName != "nora" || hook.ToolCall.Args.ToolName != m.tool.Name {
		m.blocked = true
		return false
	}
	call := turn.Call{ID: hook.ToolCall.ID, Name: m.tool.Name, Arguments: argsOrEmpty(hook.ToolCall.Args.Arguments)}
	if _, err := callDigest(call); err != nil {
		m.blocked = true
		return false
	}
	m.conversation, m.step, m.call = hook.ConversationID, hook.StepIdx, call
	return true
}

func (m *agyMCP) take(name, conversation string, args json.RawMessage) (turn.Call, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := turn.Call{ID: m.call.ID, Name: name, Arguments: argsOrEmpty(args)}
	a, err := callDigest(c)
	b, _ := callDigest(m.call)
	if err != nil || m.blocked || m.dispatched || c.ID == "" || conversation != m.conversation || a != b {
		m.blocked = true
		return turn.Call{}, false
	}
	m.dispatched = true
	return m.call, true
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
		res["result"] = map[string]any{"tools": []clientTool{m.tool}}
	case "tools/call":
		c, ok := m.take(rpc.Params.Name, rpc.Params.Meta.Conversation, rpc.Params.Arguments)
		if !ok {
			w.WriteHeader(400)
			return
		}
		value, err := m.exchange(c)
		if err != nil || r.Context().Err() != nil {
			w.WriteHeader(503)
			return
		}
		m.mu.Lock()
		m.returned, m.output = true, value
		m.mu.Unlock()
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
	decl, err := json.Marshal(m.tool)
	if err != nil {
		return turn.ErrInvalid
	}
	agent := strings.Replace(agyAgent, "Answer with text only", "Answer with an optional client function", 1)
	agent = strings.Replace(agent, "Do not call tools.", "The only available client function is on the nora MCP server. When needed use call_mcp_tool with ServerName nora, ToolName "+m.tool.Name+" and Arguments as a JSON object. Wait for its actual result before replying. Function declaration: "+string(bytes.ReplaceAll(decl, []byte("@"), []byte(`\u0040`))), 1)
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
	s.args[i+1] = `{"allowNonWorkspaceAccess":false,"toolPermission":"request-review","permissions":{"allow":["mcp(nora/` + m.tool.Name + `)"],"deny":["read_file(*)","write_file(*)","read_url(*)","execute_url(*)","command(*)"]}}`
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
	c := turn.Call{ID: m.call.ID, Name: params.ToolName, Arguments: argsOrEmpty(params.Arguments)}
	a, err := callDigest(c)
	b, _ := callDigest(m.call)
	return err == nil && a == b && !m.blocked && m.returned && m.conversation == conversation && m.step == step && params.ServerName == "nora" && output == m.output
}
func (m *agyMCP) validEnd(done bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.blocked && done == m.returned && done == (m.call.ID != "")
}

func (r Runner) runAgyTool(ctx context.Context, s session, input []byte, tool clientTool, job *toolJob) error {
	if job.agy == nil || !job.agy.current(r) || s.lock == nil {
		return turn.ErrUnavailable
	}
	s.bridge = &agyMCP{tool: tool, exchange: job.exchange}
	stop, err := s.bridge.start(ctx, &s)
	if err != nil {
		return err
	}
	defer stop()
	return r.stream(ctx, s, agyInput(input), job.send, nil)
}
