//go:build unix

package textcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Suspend a synthetic client call at the same exchange used by the MCP server.
// Keep the real home lock, login probe, checkpoint and Runner.Run resume path.
func pendingAgyCall(t *testing.T) (Runner, turn.Request, *toolJob) {
	t.Helper()
	r := agyProcessFixture(t).WithAgyMCP()
	t.Cleanup(r.Close)
	q := agyQuestion()
	q.Tools = []json.RawMessage{json.RawMessage(`{"type":"function","name":"run_tests","parameters":{"type":"object"}}`)}
	login, err := os.Lstat(r.agyLoginFile())
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.openSession(q.Model)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	j := &toolJob{
		scope: q.Scope, session: s, ctx: ctx, cancel: cancel,
		agy:    &agyProcess{binary: r.Binary, home: r.Home, account: r.Account, login: login},
		result: make(chan string), events: make(chan turn.Event), done: make(chan struct{}),
		expiry: time.AfterFunc(time.Hour, func() {}),
	}
	r.sdk.pending = j
	go func() {
		defer close(j.done)
		defer s.close()
		result, err := j.exchange(turn.Call{ID: "orig-id", Name: "run_tests", Arguments: "{}"})
		if err == nil {
			_ = j.send(turn.Event{Delta: result})
		}
		<-ctx.Done()
	}()
	call := <-j.events
	j.match, err = checkpoint(q, *call.Call)
	if err != nil {
		t.Fatal(err)
	}
	q.Input = append(q.Input,
		json.RawMessage(`{"type":"function_call","name":"run_tests","call_id":"orig-id","arguments":"{}"}`),
		json.RawMessage(`{"type":"function_call_output","call_id":"orig-id","output":"receipt"}`))
	return r, q, j
}

func TestAgyResumeRetiresPendingJob(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"cancel", context.Canceled},
		{"account", turn.ErrUnavailable},
		{"login-switch", account.ErrMismatch},
		{"credentials", turn.ErrUnavailable},
		{"expiry", turn.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, q, j := pendingAgyCall(t)
			if err := r.BeforeRefresh(t.Context()); !errors.Is(err, turn.ErrBusy) {
				t.Fatal("pending job did not guard account", err)
			}
			switch tc.name {
			case "account":
				r.Account = "other@example.org"
			case "login-switch":
				const other = "#!/bin/sh\necho 'Signed in as other@example.org (Google OAuth).'\n"
				if err := os.WriteFile(r.Binary, []byte(other), 0700); err != nil {
					t.Fatal(err)
				}
			case "credentials":
				if err := os.WriteFile(r.agyLoginFile(), []byte("replaced"), 0600); err != nil {
					t.Fatal(err)
				}
			case "expiry":
				// Simulate the race where the deadline fired just before
				// resume acquired the slot, but cleanup has yet to run.
				j.expiry.Stop()
				fired := make(chan struct{})
				j.expiry = time.AfterFunc(0, func() { close(fired) })
				<-fired
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var got string
			err := r.Run(ctx, q, func(e turn.Event) error {
				if tc.name != "cancel" || got != "" || e.Delta != "receipt" {
					t.Fatal("unexpected delivery")
				}
				got = e.Delta
				cancel()
				return nil
			})
			if !errors.Is(err, tc.want) || (tc.name == "cancel" && got == "") {
				t.Fatalf("resume error=%v, delivered=%t", err, got != "")
			}
			if r.sdk.pending != nil || j.ctx.Err() != context.Canceled || r.BeforeRefresh(t.Context()) != nil {
				t.Fatal("pending job or credential guard survived resume")
			}
			select {
			case <-j.done:
			default:
				t.Fatal("job still running")
			}
			if _, err := os.Stat(filepath.Dir(j.dir)); !os.IsNotExist(err) {
				t.Fatal("workspace retained")
			}
			if err := r.withSession(q.Model, func(session) error { return nil }); err != nil {
				t.Fatal("home lock retained", err)
			}
			if err := r.Run(t.Context(), q, func(turn.Event) error { t.Fatal("replayed receipt"); return nil }); !errors.Is(err, turn.ErrInvalid) {
				t.Fatal("accepted stale receipt", err)
			}
		})
	}
}
