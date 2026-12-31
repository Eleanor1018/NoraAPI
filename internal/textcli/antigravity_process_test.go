//go:build unix

package textcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func agyProcessFixture(t *testing.T) Runner {
	t.Helper()
	r := agyFixture(t).WithAgyReuse()
	t.Cleanup(r.Close)
	const cli = `#!/bin/sh
case "$*" in
"login --status") echo 'Signed in as owner@example.org (Google OAuth).';exit 0;;
"models") printf 'gemini-test\tGemini\n';exit 0;;
"usage --json") exit 1;;
esac
echo '{"event":"init","conversation_id":"abc","init":{"model":"gemini-test"}}'
n=0
while IFS= read -r line;do
 n=$((n+1))
 case "$n:$line" in
  2:*original*) exit 1;;
  *:*testcancel*) read -r more;exit 1;;
  *:*testtool*) echo '{"event":"step_update","step_update":{"conversation_id":"abc","step_type":"tool","state":"ERROR"}}';;
 esac
 echo '{"event":"step_update","step_update":{"conversation_id":"abc","step_type":"agent_response","state":"DONE","text_delta":"ok"}}'
 printf '{"event":"result","result":{"conversation_id":"abc","num_turns":%d,"response":"ok","status":"SUCCESS","usage":{"input_tokens":%d,"cache_read_tokens":%d}}}\n' "$n" "$((10*n))" "$((8*(n-1)))"
done
`
	if err := os.WriteFile(r.Binary, []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	return r
}

func agyQuestion() turn.Request {
	return turn.Request{Model: "gemini-test", Scope: strings.Repeat("a", 64), Input: []json.RawMessage{turn.TextMessage("user", "original")}}
}

func followAgy(q turn.Request, prompt string) turn.Request {
	q.Input = append(q.Input, turn.TextMessage("assistant", "ok"), turn.TextMessage("user", prompt))
	return q
}

func TestAgyProcessIsolation(t *testing.T) {
	r := agyProcessFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	run := func(q turn.Request, cache int64) {
		t.Helper()
		var got int64 = -1
		err := r.Run(ctx, q, func(e turn.Event) error {
			if e.Usage != nil {
				got = *e.Usage.Cached
			}
			return nil
		})
		if err != nil || got != cache {
			t.Fatal("wrong continuation", err, got, cache)
		}
	}
	q := agyQuestion()
	run(q, 0)
	old := r.slot.p.dir
	q = followAgy(q, "more")
	run(q, 8)
	q = followAgy(q, "switch")
	q.Scope = strings.Repeat("b", 64)
	run(q, 0)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old workspace retained")
	}
	q = followAgy(q, "changed")
	q.Input[0] = turn.TextMessage("user", "edited")
	run(q, 0)
	q = followAgy(q, "another")
	q.Input[len(q.Input)-2] = turn.TextMessage("assistant", "different")
	run(q, 0)
	q = followAgy(q, "changed instructions")
	q.Instructions = "something new"
	run(q, 0)
	q.Scope = ""
	run(q, 0)
	if r.slot.p != nil {
		t.Fatal("retained anonymous session")
	}
	run(agyQuestion(), 0)
	if a, err := r.Probe(ctx, q.Model, nil); err != nil || !a.CanDispatch("antigravity") || r.slot.p != nil {
		t.Fatal("probe did not retire session", a, err)
	}
}

func TestAgyProcessTermination(t *testing.T) {
	r := agyProcessFixture(t)
	emit := func(turn.Event) error { return nil }
	q := agyQuestion()
	if err := r.Run(t.Context(), q, emit); err != nil {
		t.Fatal(err)
	}
	next := followAgy(q, "testtool")
	dir := r.slot.p.dir
	if err := r.Run(t.Context(), next, emit); !errors.Is(err, turn.ErrToolBlocked) || r.slot.p != nil {
		t.Fatal("tool", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("retained blocked conversation")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := r.Run(ctx, followAgy(q, "testcancel"), emit); !errors.Is(err, context.DeadlineExceeded) || r.slot.p != nil {
		t.Fatal("cancel", err)
	}
	if err := r.Run(t.Context(), q, emit); err != nil {
		t.Fatal(err)
	}
	r.Account = "other@example.org"
	if err := r.Run(t.Context(), next, emit); !errors.Is(err, account.ErrMismatch) || r.slot.p != nil {
		t.Fatal("switched account", err)
	}
	r.Close()
	if err := r.Run(t.Context(), q, emit); !errors.Is(err, turn.ErrUnavailable) {
		t.Fatal("reopened slot")
	}
}

func TestAgyIdleExpiryAndCancelledDelivery(t *testing.T) {
	r := agyProcessFixture(t)
	emit := func(turn.Event) error { return nil }
	q := agyQuestion()
	if err := r.Run(t.Context(), q, emit); err != nil {
		t.Fatal(err)
	}
	slot := r.slot
	slot.mu.Lock()
	dir := slot.p.dir
	slot.idle.Stop()
	slot.expireAfter(5 * time.Millisecond)
	slot.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for {
		slot.mu.Lock()
		expired := slot.p == nil && slot.idle == nil
		slot.mu.Unlock()
		if expired {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("idle process not retired")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("idle directory retained")
	}
	if err := r.Run(t.Context(), q, emit); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("disconnected")
	if err := r.Run(t.Context(), followAgy(q, "new"), func(turn.Event) error { return stop }); !errors.Is(err, stop) || slot.p != nil {
		t.Fatal("reused interrupted conversation", err)
	}
}

func TestAgySharedSubscriptionLifecycle(t *testing.T) {
	r := agyProcessFixture(t)
	models := []string{"absent", "gemini-test", "gemini-other"}
	m := account.MonitorModels(t.Context(), r, r.Provider, models, time.Hour)
	defer m.Close()
	if a := m.AccountStatus(); !a.ValidFor(models) || !a.CanDispatchModel(r.Provider, "gemini-test") {
		t.Fatal("missing sibling blocked the shared login", a)
	}
	run := func(model string, want error) {
		t.Helper()
		q := agyQuestion()
		q.Model = model
		err := m.Run(t.Context(), q, func(turn.Event) error { return nil })
		if !errors.Is(err, want) {
			t.Fatal(model, err, want)
		}
	}
	run("gemini-other", turn.ErrUnavailable)
	run("gemini-test", nil)
	if err := os.Remove(r.agyLoginFile()); err != nil {
		t.Fatal(err)
	}
	run("gemini-test", turn.ErrUnavailable)
	if a := m.AccountStatus(); a.Login != account.LoginRequired || r.slot.p != nil {
		t.Fatal("did not retire revoked login", a)
	}
	if err := os.WriteFile(r.agyLoginFile(), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	run("gemini-test", turn.ErrUnavailable)
	a, err := r.ProbeModels(t.Context(), models, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.Observe(a)
	run("gemini-test", nil)
	run("gemini-other", turn.ErrUnavailable)
}

// Missing credentials would produce a login error if an unsupported client
// request reached the subscription process.
func TestAgyRejectsClientToolsBeforeLogin(t *testing.T) {
	r := agyFixture(t).WithAgyReuse()
	defer r.Close()
	if err := os.Remove(r.agyLoginFile()); err != nil {
		t.Fatal(err)
	}
	call := json.RawMessage(`{"type":"function_call","call_id":"one","name":"client_read","arguments":"{}"}`)
	result := json.RawMessage(`{"type":"function_call_output","call_id":"one","output":"private"}`)
	q := agyQuestion()
	for _, tc := range []struct {
		name           string
		history, tools []json.RawMessage
	}{
		{"declaration", nil, []json.RawMessage{json.RawMessage(`{"type":"function","name":"client_read","parameters":{"type":"object"}}`)}},
		{"unsolicited", []json.RawMessage{result}, nil},
		{"reordered", []json.RawMessage{result, call}, nil},
		{"replayed", []json.RawMessage{call, result, result}, nil},
		{"completed", []json.RawMessage{call, result}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := q
			req.Input = append(req.Input, tc.history...)
			req.Tools = tc.tools
			err := r.Run(t.Context(), req, func(turn.Event) error { t.Fatal("unexpected event"); return nil })
			if !errors.Is(err, turn.ErrInvalid) || errors.Is(err, turn.ErrToolBlocked) || r.slot.p != nil {
				t.Fatal("client tools reached Runner", err)
			}
		})
	}
}
