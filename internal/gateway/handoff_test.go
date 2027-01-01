package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

func newAntigravityPair(t *testing.T, run func(string, turn.Request, turn.Emit) error) (*Gateway, http.Handler) {
	t.Helper()
	tokens(t)
	g, err := Load(strings.NewReader(bootstrap))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":2}`).Code != 201 {
		t.Fatal("seat")
	}
	for _, name := range []string{"east", "west"} {
		id := worker.Identity{ID: name, Seat: "s", Model: "m", Provider: "antigravity", AuthMode: account.Subscription, AntigravityMCP: true}
		secret := os.Getenv("SECRET") + name
		runner := fleetRunner(func(_ context.Context, r turn.Request, emit turn.Emit) error {
			return run(name, r, emit)
		})
		srv := httptest.NewServer(worker.Handler(id, secret, runner))
		t.Cleanup(srv.Close)
		add := `{"id":"` + name + `","seat":"s","provider":"antigravity","kind":"runner","protocol":"responses","connection":"http","url":"` + srv.URL + `","model":"m","secret":"` + secret + `","antigravity_mcp":true}`
		if call(h, "POST", "/admin/api/backends", "ADMIN", add).Code != 201 {
			t.Fatal("register", name)
		}
		listed := true
		g.pool.ObserveRunner(name, &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: &listed}, true)
	}
	newKey(t, h, "CLIENT", `"models":["m"]`)
	return g, h
}

func postToolHistory(h http.Handler, thread, tools string, history []json.RawMessage) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(history)
	body := `{"model":"m","stream":true,"tools":` + tools + `,"input":` + string(raw) + `}`
	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+os.Getenv("CLIENT"))
	r.Header.Set("Thread-Id", thread)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, r)
	return out
}

func completedTool(t *testing.T, body, callID string) json.RawMessage {
	t.Helper()
	var terminal struct {
		Type     string
		Response struct{ Output []json.RawMessage }
	}
	for line := range strings.SplitSeq(body, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok && json.Unmarshal([]byte(data), &terminal) == nil && terminal.Type == "response.completed" {
			break
		}
	}
	if terminal.Type != "response.completed" || len(terminal.Response.Output) != 1 || !strings.Contains(string(terminal.Response.Output[0]), callID) {
		t.Fatal("missing tool handoff")
	}
	return terminal.Response.Output[0]
}

func TestAntigravityBoundToolReturn(t *testing.T) {
	const callID = "private-call"
	var calls atomic.Int32
	g, h := newAntigravityPair(t, func(name string, r turn.Request, emit turn.Emit) error {
		calls.Add(1)
		if name != "east" || len(r.Scope) != 64 || len(r.Tools) != 1 || r.Model != "m" {
			return turn.ErrInvalid
		}
		if len(r.Input) == 1 {
			return emit(turn.Event{Call: &turn.Call{ID: callID, Name: "run_tests", Arguments: "{}"}})
		}
		var result struct{ Output string }
		if len(r.Input) != 3 || json.Unmarshal(r.Input[2], &result) != nil || len(result.Output) > 8192 {
			return turn.ErrInvalid
		}
		return emit(turn.Event{Delta: result.Output})
	})
	history := []json.RawMessage{turn.TextMessage("user", "Use run_tests once")}
	send := func(thread string, want int) string {
		t.Helper()
		const tools = `[{"type":"function","name":"run_tests","parameters":{"type":"object","properties":{},"additionalProperties":false,"required":[]}}]`
		out := postToolHistory(h, thread, tools, history)
		if out.Code != want {
			t.Fatalf("HTTP %d want %d", out.Code, want)
		}
		return out.Body.String()
	}
	const thread = "private-thread"
	first := completedTool(t, send(thread, 200), callID)
	receipt := rand.Text()
	history = append(history, first, json.RawMessage(`{"type":"function_call_output","call_id":"`+callID+`","output":"`+receipt+`"}`))
	send("wrong-scope", 400)
	history = append(history, turn.TextMessage("user", "extra"))
	send(thread, 400)
	history[3] = history[2]
	send(thread, 400)
	history = history[:3]
	history[1], history[2] = history[2], history[1]
	send(thread, 400)
	history[1], history[2] = history[2], history[1]
	g.pool.Drain("east", true)
	send(thread, 503)
	g.pool.Drain("east", false)
	// A rejected checkpoint never reached the suspended CLI. The client can
	// correct the payload once, with the original ID and remaining deadline.
	good := history[2]
	history[2] = json.RawMessage(`{"type":"function_call_output","call_id":"` + callID + `","output":"` + strings.Repeat("x", 8193) + `"}`)
	send(thread, 400)
	history[2] = good
	if !strings.Contains(send(thread, 200), receipt) {
		t.Fatal("lost client receipt")
	}
	send(thread, 400)
	if calls.Load() != 3 {
		t.Fatal("unexpected dispatch count", calls.Load())
	}
	rows := requestLog(t, h, "?outcome=completed", receipt, callID, thread, "run_tests").Items
	if len(rows) != 2 || rows[0].Backend != "east" || rows[0].Selection != "handoff" || rows[1].Candidates != 2 {
		t.Fatal(rows)
	}
}

func TestLatestToolResult(t *testing.T) {
	for _, tc := range []struct{ protocol, body, want string }{
		{backend.Responses, `{"input":[{"type":"function_call_output","call_id":"past"},{"type":"message"}]}`, ""},
		{backend.Responses, `{"input":[{"type":"custom_tool_call_output","call_id":"new"}]}`, "new"},
		{backend.Anthropic, `{"messages":[{"content":[{"type":"tool_result","tool_use_id":"new"}]}]}`, "new"},
		{backend.Gemini, `{"contents":[{"parts":[{"functionResponse":{"id":"new"}}]}]}`, "new"},
		{backend.Gemini, `{"contents":[{"parts":[{"function_response":{"id":"new"}}]}]}`, "new"},
	} {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(tc.body), &fields) != nil || runnerResult(tc.protocol, fields) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestNativeResultSequence(t *testing.T) {
	const use = `{"type":"function_call","call_id":"ID"}`
	const reply = `{"type":"function_call_output","call_id":"ID"}`
	const pair = use + "," + reply
	const msg = `{"role":"user","content":"test"}`
	items := make([]string, turn.MaxAgyCalls+1)
	for i := range items {
		items[i] = strings.ReplaceAll(pair, "ID", strconv.Itoa(i))
	}
	for _, tc := range []struct {
		input string
		count int
	}{
		{msg, 0},
		{msg + "," + strings.Join(items[:turn.MaxAgyCalls], ","), turn.MaxAgyCalls},
		{msg + "," + strings.Join(items, ","), -1},
		{pair + "," + pair, -1},
		{use + "," + items[0] + "," + reply, -1},
		{pair + "," + use, -1},
		{pair + "," + msg + "," + items[0], -1},
		{items[0] + "," + use + "," + strings.ReplaceAll(reply, "ID", "0"), -1},
		{strings.ReplaceAll(use, "function_call", "tool_use") + "," + reply, -1},
	} {
		calls, valid := nativeResults(backend.Responses, map[string]json.RawMessage{"input": json.RawMessage("[" + tc.input + "]")})
		if valid != (tc.count >= 0) || valid && len(calls) != tc.count {
			t.Fatal(tc.input, valid, calls)
		}
		if valid {
			for i, id := range calls {
				if id != strconv.Itoa(i) {
					t.Fatal("changed order", calls)
				}
			}
		}
	}
	const blocks = `{"type":"tool_use","id":"a"},{"type":"tool_result","tool_use_id":"a"}`
	msgs := `[{"content":[` + blocks + "," + strings.ReplaceAll(blocks, `"a"`, `"b"`) + `]}]`
	if _, ok := nativeResults(backend.Anthropic, map[string]json.RawMessage{"messages": json.RawMessage(msgs)}); ok {
		t.Fatal("Claude SDK still has a single handoff")
	}
}

// Two independent tasks use a single thread. Both compete for affinity,
// but only their own ordered checkpoints can grant a continuation.
func TestAntigravityInterleavedHandoffs(t *testing.T) {
	const tools = `[{"type":"function","name":"read","parameters":{"type":"object"}},{"type":"function","name":"test","parameters":{"type":"object"}}]`
	const thread = "shared-thread"
	var dispatches atomic.Int32
	g, h := newAntigravityPair(t, func(name string, r turn.Request, emit turn.Emit) error {
		dispatches.Add(1)
		if len(r.Tools) != 2 || len(r.Input) == 0 || !strings.Contains(string(r.Input[0]), name) {
			return turn.ErrInvalid
		}
		switch len(r.Input) {
		case 1:
			return emit(turn.Event{Call: &turn.Call{ID: name + "-read", Name: "read", Arguments: "{}"}})
		case 3:
			return emit(turn.Event{Call: &turn.Call{ID: name + "-test", Name: "test", Arguments: "{}"}})
		case 5:
			return emit(turn.Event{Delta: name + "-done"})
		}
		return turn.ErrInvalid
	})
	send := func(history []json.RawMessage) *httptest.ResponseRecorder {
		return postToolHistory(h, thread, tools, history)
	}
	step := func(history []json.RawMessage, id string) []json.RawMessage {
		t.Helper()
		out := send(history)
		item := completedTool(t, out.Body.String(), id)
		result := json.RawMessage(`{"type":"function_call_output","call_id":"` + id + `","output":"` + rand.Text() + `"}`)
		return append(history, item, result)
	}

	a := step([]json.RawMessage{turn.TextMessage("user", "east")}, "east-read")
	b := step([]json.RawMessage{turn.TextMessage("user", "west")}, "west-read")
	a = step(a, "east-test")
	b = step(b, "west-test")
	spliced := append(a[:3:3], b[3:]...)
	if send(spliced).Code != 400 || send(a[:3]).Code != 400 || dispatches.Load() != 4 {
		t.Fatal("spliced or old reply reached a Runner")
	}
	g.pool.Drain("east", true)
	if out := send(b); out.Code != 200 || !strings.Contains(out.Body.String(), "west-done") {
		t.Fatal("west lost its pending job")
	}
	if send(a).Code != 503 || dispatches.Load() != 5 {
		t.Fatal("moved the east result to the now idle west replica")
	}
	g.pool.Drain("east", false)
	replies := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { replies <- send(a) }()
	}
	first, second := <-replies, <-replies
	if first.Code != 200 {
		first, second = second, first
	}
	if first.Code != 200 || !strings.Contains(first.Body.String(), "east-done") || second.Code != 400 || dispatches.Load() != 6 {
		t.Fatal("expected exactly one delivery", first.Code, second.Code, dispatches.Load())
	}
	rows := requestLog(t, h, "?outcome=completed", thread, "east-test", "west-test").Items
	if len(rows) != 6 {
		t.Fatal("missing completed requests", len(rows))
	}
	for _, r := range rows[:4] {
		if r.Selection != "handoff" || r.Candidates != 1 {
			t.Fatal("not a bound handoff", r)
		}
	}
}
