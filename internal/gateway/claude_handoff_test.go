package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type sdkStub struct {
	mu     sync.Mutex
	scopes []string
}

func (s *sdkStub) Run(_ context.Context, r turn.Request, emit turn.Emit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scopes = append(s.scopes, r.Scope)
	if len(r.Tools) != 1 || len(r.Scope) != 64 {
		return turn.ErrInvalid
	}
	if len(r.Input) == 1 {
		return emit(turn.Event{Call: &turn.Call{Name: "read", ID: "call_A", Arguments: "{}"}})
	}
	var v struct {
		Type, Output string
		ID           string `json:"call_id"`
	}
	if len(r.Input) != 3 || r.Scope != s.scopes[0] || json.Unmarshal(r.Input[2], &v) != nil || v.Type != "function_call_output" || v.ID != "call_A" || v.Output != "private" {
		return turn.ErrInvalid
	}
	return emit(turn.Event{Delta: "done"})
}

func TestClaudeSDKMessages(t *testing.T) {
	tokens(t)
	stub := new(sdkStub)
	id := worker.Identity{ID: "home", Provider: "claude", AuthMode: account.Subscription, Model: "model", Seat: "s", ClaudeSDK: true}
	srv := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), stub))
	defer srv.Close()
	config := strings.NewReplacer(`"provider":"codex"`, `"provider":"claude","claude_sdk":true,"auth_mode":"subscription"`, `"connection":"reverse"`, `"connection":"http","url":"`+srv.URL+`"`).Replace(reverseConfig)
	g, err := Load(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	listed := true
	g.pool.ObserveRunner("home", &account.Snapshot{Login: account.Verified, Listed: &listed, CheckedAt: 1}, true)
	h := g.Handler(nil)
	newKey(t, h, "CLIENT", `"models":["model"]`)
	const input = `{"model":"model","tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"question"}`
	const pair = `,{"role":"assistant","content":[{"type":"tool_use","name":"read","id":"call_A","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_A","content":"private"}]}`
	for _, tc := range []struct {
		key, hint, msg, contains string
		code                     int
	}{
		{"KEY", "", input, "invalid_request_error", 400},
		{"KEY", "same", input + strings.Replace(pair, `"type":"tool_result"`, `"type":"tool_result","is_error":true`, 1), "invalid_request_error", 400},
		{"KEY", "same", strings.Replace(input, `"tools"`, `"metadata":{},"tools"`, 1), "invalid_request_error", 400},
		{"KEY", "same", input, `"id":"call_A"`, 200},
		{"CLIENT", "same", input + pair, "invalid_request_error", 400},
		{"KEY", "same", input + strings.ReplaceAll(pair, "call_A", "call_B"), "invalid_request_error", 400},
		{"KEY", "same", input + pair, "done", 200},
		{"KEY", "same", input + pair, "invalid_request_error", 400},
	} {
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(tc.msg+"]}"))
		req.Header.Set("X-API-Key", os.Getenv(tc.key))
		req.Header.Set("Thread-Id", tc.hint)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != tc.code || !strings.Contains(out.Body.String(), tc.contains) {
			t.Fatalf("HTTP %d %s", out.Code, out.Body)
		}
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.scopes) != 2 || stub.scopes[0] != stub.scopes[1] {
		t.Fatal("an unbound or repeated result reached the Runner")
	}
	for _, broken := range []string{strings.Replace(config, `"claude"`, `"gemini"`, 1), strings.Replace(config, `"subscription"`, `"api_key"`, 1)} {
		if _, err := Load(strings.NewReader(broken)); err == nil {
			t.Fatal("accepted invalid capability")
		}
	}
}
