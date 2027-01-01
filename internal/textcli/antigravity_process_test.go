//go:build unix

package textcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
"login --status")
 printf x >> "$HOME/logins"
 if [ -f "$HOME/logout" ]; then echo 'Error: not signed in' >&2;exit 1;fi
 echo 'Signed in as owner@example.org (Google OAuth).';exit 0;;
"models")
 if [ -f "$HOME/delisted" ]; then printf 'gemini-other\tOther\n';exit 0;fi
 printf 'gemini-test\tGemini\n';exit 0;;
"usage --json")
 if [ ! -f "$HOME/usage" ]; then exit 1;fi
 read -r remaining < "$HOME/usage"
 printf '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":%s}]}]}}}\n' "$remaining";exit 0;;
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

func TestAgyProbePreservesContinuation(t *testing.T) {
	r := agyProcessFixture(t)
	q := agyQuestion()
	run := func(cache int64) {
		t.Helper()
		var got int64 = -1
		err := r.Run(t.Context(), q, func(e turn.Event) error {
			if e.Usage != nil && e.Usage.Cached != nil && e.Usage.Input != nil {
				got = *e.Usage.Cached
				if *e.Usage.Input-got != 10 {
					t.Fatal("wrong uncached input", *e.Usage.Input, got)
				}
			}
			return nil
		})
		if err != nil || got != cache {
			t.Fatal("unexpected continuation", err, got, cache)
		}
		q = followAgy(q, "more")
	}
	run(0)
	p, idle := r.slot.p, r.slot.idle
	home := filepath.Dir(p.dir)
	models := []string{"gemini-other", q.Model}
	if a, err := r.ProbeModels(t.Context(), models, nil); err != nil || !a.CanDispatchModel(r.Provider, q.Model) || a.Primary != nil {
		t.Fatal("missing usage changed availability", a, err)
	}
	if err := os.WriteFile(filepath.Join(home, "usage"), []byte("0.71\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var early account.Snapshot
	a, err := r.ProbeModels(t.Context(), models, func(s account.Snapshot) { early = s })
	if err != nil || !a.ValidFor(models) || !early.CanDispatchModel(r.Provider, q.Model) ||
		early.Primary != nil || a.Primary == nil || *a.Primary.Used != 29 || a.Blocked() {
		t.Fatal("missed catalog or weekly quota", early, a, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.ProbeModels(ctx, models, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled probe", err)
	}
	if r.slot.p != p || r.slot.idle != idle {
		t.Fatal("probe lost the session or renewed its lease")
	}
	run(8)
	run(8)
	if got, err := os.ReadFile(filepath.Join(home, "logins")); err != nil || len(got) != 5 {
		t.Fatal("expected three turn and two probe login checks", len(got), err)
	}
	if err := os.WriteFile(r.agyLoginFile(), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	run(0)
	if r.slot.p == p {
		t.Fatal("reused conversation across replaced credentials")
	}
}

func TestAgyProbeRetiresIneligibleSession(t *testing.T) {
	for _, tc := range []struct {
		marker string
		want   error
	}{
		{"logout", account.ErrLogin},
		{"delisted", nil},
		{"usage", nil},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			r := agyProcessFixture(t)
			q := agyQuestion()
			if err := r.Run(t.Context(), q, func(turn.Event) error { return nil }); err != nil {
				t.Fatal(err)
			}
			home := filepath.Dir(r.slot.p.dir)
			if err := os.WriteFile(filepath.Join(home, tc.marker), []byte("0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			a, err := r.ProbeModels(t.Context(), []string{q.Model, "gemini-other"}, nil)
			if !errors.Is(err, tc.want) || a.CanDispatchModel(r.Provider, q.Model) || r.slot.p != nil || r.slot.idle != nil {
				t.Fatal("retained ineligible process", a, err)
			}
			if tc.marker == "usage" && (!a.Limited || a.Primary == nil || *a.Primary.Used != 100) {
				t.Fatal("lost quota denial", a)
			}
			if tc.marker == "delisted" && !a.CanDispatchModel(r.Provider, "gemini-other") {
				t.Fatal("lost sibling listing", a)
			}
			if _, err := os.Stat(home); !os.IsNotExist(err) {
				t.Fatal("retained workspace")
			}
		})
	}
}

func TestAgyTurnBudget(t *testing.T) {
	r := agyProcessFixture(t)
	q := agyQuestion()
	for i := 1; i <= 16; i++ {
		if err := r.Run(t.Context(), q, func(turn.Event) error { return nil }); err != nil {
			t.Fatal(i, err)
		}
		if i < 16 && (r.slot.p == nil || r.slot.p.stream.turns != i) {
			t.Fatal("unexpected rotation", i)
		}
		q = followAgy(q, "more")
	}
	if r.slot.p != nil || r.slot.idle != nil {
		t.Fatal("exceeded the 16 turn budget")
	}
}
