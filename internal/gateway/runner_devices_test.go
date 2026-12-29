package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

// The mock CLI has no path to either device's workspace. It can see only
// the tool result supplied by that client on the following turn.
type deviceRunner struct {
	calls chan turn.Request
}

func (*deviceRunner) AccountStatus() *account.Snapshot {
	return &account.Snapshot{Login: account.Verified, CheckedAt: time.Now().Unix()}
}

func (d *deviceRunner) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	select {
	case d.calls <- req:
	case <-ctx.Done():
		return ctx.Err()
	}
	switch req.Instructions {
	case "hold":
		if err := emit(turn.Event{Delta: "start"}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	case "fail":
		if err := emit(turn.Event{Delta: "partial"}); err != nil {
			return err
		}
		return turn.ErrUnavailable
	}
	if len(req.Input) == 1 {
		return emit(turn.Event{Call: &turn.Call{ID: "local", Name: "read_file", Arguments: `{"path":"marker"}`}})
	}
	var result struct{ Type, Output string }
	if len(req.Input) != 3 || json.Unmarshal(req.Input[2], &result) != nil || result.Type != "function_call_output" {
		return turn.ErrInvalid
	}
	return emit(turn.Event{Delta: result.Output})
}

func TestTwoProjectsOneReverseSubscription(t *testing.T) {
	tokens(t)
	cfg := strings.NewReplacer(`"model":"model"`, runnerGrant, `"capacity":1`, `"capacity":3`).Replace(reverseConfig)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	id := worker.Identity{ID: "home", Seat: "s", Models: []string{"alpha", "beta"}}
	cli := &deviceRunner{calls: make(chan turn.Request, 12)}
	secret := os.Getenv("SECRET")
	go tunnel.Connect(ctx, server.URL, id.ID, secret, worker.Handler(id, secret, cli))
	wait := func(ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatal("timed out waiting for runner")
			case <-time.After(time.Millisecond):
			}
		}
	}
	wait(func() bool { return g.pool.Status().Workers[0].Healthy })
	first := newKey(t, h, "LAPTOP", `"project":"`+newProject(t, h, "laptop")+`","models":["alpha"]`)
	newKey(t, h, "DESKTOP", `"project":"`+newProject(t, h, "desktop")+`","models":["alpha","beta"]`)
	const thread = "same-private-thread"
	request := func(c context.Context, key, model, instructions, output string) *httptest.ResponseRecorder {
		input := []json.RawMessage{turn.TextMessage("user", "read my local marker")}
		if output != "" {
			input = append(input, json.RawMessage(`{"type":"function_call","call_id":"local","name":"read_file","arguments":"{}"}`),
				json.RawMessage(`{"type":"function_call_output","call_id":"local","output":"`+output+`"}`))
		}
		payload, _ := json.Marshal(map[string]any{"model": model, "stream": true, "input": input, "instructions": instructions})
		r := httptest.NewRequestWithContext(c, "POST", "/v1/responses", strings.NewReader(string(payload)))
		r.Header.Set("Authorization", "Bearer "+os.Getenv(key))
		r.Header.Set("Thread-Id", thread)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	next := func() turn.Request {
		t.Helper()
		select {
		case req := <-cli.calls:
			return req
		case <-ctx.Done():
			t.Fatal("no dispatch")
			return turn.Request{}
		}
	}
	var private = []string{thread, secret, "read my local marker"}
	scopes := map[string]string{}
	for _, key := range []string{"LAPTOP", "DESKTOP"} {
		path := filepath.Join(t.TempDir(), "marker")
		if err := os.WriteFile(path, []byte(rand.Text()), 0600); err != nil {
			t.Fatal(err)
		}
		w := request(ctx, key, "alpha", "", "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "read_file") {
			t.Fatal("missing tool call", w.Code)
		}
		scope := next().Scope
		if scope == "" || scope == thread || scope == scopes["LAPTOP"] {
			t.Fatal("missing or shared project scope")
		}
		scopes[key] = scope
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		w = request(ctx, key, "alpha", "", string(data))
		if w.Code != 200 || !strings.Contains(w.Body.String(), string(data)) || next().Scope != scope {
			t.Fatal("lost local result or thread continuity")
		}
		private = append(private, string(data), scope)
	}
	if request(ctx, "LAPTOP", "beta", "", "").Code != 404 || call(h, "POST", "/v1/messages", "LAPTOP", `{"model":"beta"}`).Code != 404 ||
		call(h, "POST", "/v1beta/models/beta:generateContent", "LAPTOP", `{}`).Code != 404 {
		t.Fatal("model restriction bypassed")
	}

	// Hold the second model while the other project waits. A revoked key
	// must be checked again before it can use the returned slot.
	active, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- request(active, "DESKTOP", "beta", "hold", "") }()
	held := next()
	if held.Model != "beta" || held.Scope == scopes["DESKTOP"] {
		t.Fatal("model switch retained scope")
	}
	queued := make(chan *httptest.ResponseRecorder, 1)
	go func() { queued <- request(ctx, "LAPTOP", "alpha", "", "") }()
	wait(func() bool { return g.pool.Status().Queued == 1 })
	if call(h, "DELETE", "/admin/api/keys/"+first, "ADMIN", "").Code != 204 {
		t.Fatal("revocation")
	}
	cancel()
	<-done
	if (<-queued).Code != 401 || len(cli.calls) != 0 {
		t.Fatal("revoked turn dispatched")
	}
	failed := request(ctx, "DESKTOP", "beta", "fail", "")
	if !strings.Contains(failed.Body.String(), "response.failed") || strings.Contains(failed.Body.String(), "response.completed") || next().Scope != held.Scope {
		t.Fatal("partial failure became a success")
	}
	if request(ctx, "DESKTOP", "alpha", "", "").Code != 200 || next().Scope != scopes["DESKTOP"] || len(cli.calls) != 0 ||
		g.pool.Status().Seats[0].Active != 0 {
		t.Fatal("replay or leaked lease after cancellation")
	}
	requestLog(t, h, "", private...)
}
