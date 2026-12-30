package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type modelTrial struct{ calls atomic.Int32 }

func (c *modelTrial) Run(_ context.Context, r turn.Request, emit turn.Emit) error {
	if r.Model != "model" || r.Scope != "" || len(r.Tools) > 0 || len(r.Input) != 1 {
		return turn.ErrInvalid
	}
	switch c.calls.Add(1) {
	case 1:
		return turn.ErrModelDenied
	case 2:
		return emit(turn.Event{Delta: " "})
	case 3:
		return emit(turn.Event{Call: &turn.Call{Name: "unwanted", ID: "c", Arguments: "{}"}})
	case 4:
		if err := emit(turn.Event{Delta: "partial"}); err != nil {
			return err
		}
		return turn.ErrUnavailable
	case 5:
		return emit(turn.Event{Delta: "PRIVATE_RESULT"})
	default:
		return turn.ErrQuota
	}
}

func TestPinnedModelTrial(t *testing.T) {
	tokens(t)
	runner := new(modelTrial)
	id := worker.Identity{Provider: "codex", ID: "home", Seat: "s", Model: "model"}
	up := httptest.NewServer(worker.Handler(id, os.Getenv("SECRET"), runner))
	defer up.Close()
	cfg := strings.Replace(reverseConfig, `"connection":"reverse"`, `"connection":"http","url":"`+up.URL+`"`, 1)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	g.pool.ObserveRunner("home", &account.Snapshot{Login: account.Verified, CheckedAt: time.Now().Unix()}, true)
	const path = "/admin/api/workers/home/models/test"
	const trial = `{"model":"model","confirm_usage":true}`
	for _, tc := range []struct {
		auth, body string
		code       int
	}{
		{"KEY", trial, 401}, {"ADMIN", `{"model":"model"}`, 400},
		{"ADMIN", `{"model":"x","confirm_usage":true}`, 409},
		{"ADMIN", `{"model":"model","confirm_usage":true,"input":"forbidden"}`, 400},
	} {
		if w := call(h, "POST", path, tc.auth, tc.body); w.Code != tc.code {
			t.Fatalf("got %d want %d", w.Code, tc.code)
		}
	}
	if runner.calls.Load() != 0 {
		t.Fatal("unexpected trial")
	}
	for i, want := range []string{"denied", "failed", "failed", "failed", "passed", "failed"} {
		w := call(h, "POST", path, "ADMIN", trial)
		var got scheduler.ModelCheck
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Status != want || got.Blocked != (i < 4) || got.CheckedAt.IsZero() || strings.Contains(w.Body.String(), "PRIVATE_RESULT") {
			t.Fatal(i, w.Code, w.Body)
		}
		status := call(h, "GET", "/admin/api/status", "ADMIN", "")
		if !strings.Contains(status.Body.String(), `"model_checks":{"model":`) || strings.Contains(status.Body.String(), "PRIVATE_RESULT") {
			t.Fatal("status missing or exposed content")
		}
		if g.pool.Status().Seats[0].Active != 0 {
			t.Fatal("leaked capacity")
		}
		if i == 0 {
			if w := call(h, "POST", "/v1/responses", "KEY", `{"model":"model","input":"x"}`); w.Code == 200 || runner.calls.Load() != 1 {
				t.Fatal("denied request reached the runner")
			}
		}
	}
	if !g.pool.Status().Seats[0].Paused || runner.calls.Load() != 6 {
		t.Fatal("quota not applied")
	}
}

func TestLateDisconnectPreservesDenial(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"/v1/responses", `{"model":"model","input":"check"}`},
		{"/v1/messages", `{"model":"model","max_tokens":20,"messages":[{"role":"user","content":"check"}]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			tokens(t)
			g, err := Load(strings.NewReader(reverseConfig))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			target := g.backends.Target("s", "model", "home")
			target.Endpoint = backend.Runner(worker.Client{Identity: worker.Identity{ID: "home", Seat: "s", Model: "model", Provider: "codex"}, URL: "http://runner", Secret: "trial", Transport: cancelOnTerminal{cancel}})
			g.pool.Observe("home", true)
			r := httptest.NewRequestWithContext(ctx, "POST", tc.path, strings.NewReader(tc.body))
			r.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
			g.Handler(nil).ServeHTTP(httptest.NewRecorder(), r)
			if !g.pool.Status().Workers[0].ModelChecks["model"].Blocked {
				t.Fatal("lost terminal denial")
			}
		})
	}
}

type cancelOnTerminal struct{ cancel context.CancelFunc }

func (c cancelOnTerminal) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Body.Close()
	c.cancel()
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"end":"model_denied"}`))}, nil
}
