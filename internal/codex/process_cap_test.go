package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestInvalidThreadLimit(t *testing.T) {
	for _, n := range []int{-1, 0, 17} {
		if _, err := (Runner{}).WithThreadLimit(n); err == nil {
			t.Errorf("accepted thread limit %d", n)
		}
	}
}

func TestFullProcessOnlyBorrowsExistingThreads(t *testing.T) {
	// Disable process launch so a rejected lease cannot touch a real profile.
	t.Setenv("CODEX_HOME", "")
	for _, tc := range []struct {
		name                 string
		limit, threads, uses int
	}{
		{"threads", 0, 7, 1}, // Default budget is eight.
		{"minimum", 1, 0, 1},
		{"custom", 12, 11, 1},
		{"maximum", 16, 15, 1},
		{"uses", 16, 0, rotateAfter - 1},
	} {
		t.Run(tc.name, func(t *testing.T) { testLastNewThread(t, tc.limit, tc.threads, tc.uses) })
	}
}

func testLastNewThread(t *testing.T, limit, threads, uses int) {
	for _, tc := range []string{"exact", "edit", "other", "pending", "limit"} {
		t.Run(tc, func(t *testing.T) {
			q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64),
				Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"read"}`)},
				Input: []json.RawMessage{turn.TextMessage("user", "first")}}
			c, h, err := prepare(q)
			if err != nil {
				t.Fatal(err)
			}
			r := Runner{offlineArgs: []string{"fixture"}}
			if limit == 0 {
				r = r.WithReuse()
			} else if r, err = r.WithThreadLimit(limit); err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			closed := false
			p := &process{rpc: &rpc{started: threads}, uses: uses,
				cancel: func() {}, close: func() { closed = true }}
			r.slot.proc = p
			err = r.withProcess(t.Context(), &q, c, h, func(s *rpc, _ []string) error {
				s.started++
				if tc == "pending" {
					s.pending = &pendingTool{scope: q.Scope, items: 1, prefix: fingerprint(q, c, q.Input),
						call: toolDigest(turn.Call{ID: "id", Name: "read", Arguments: "{}"})}
				} else {
					s.threads = map[string]checkpoint{q.Scope: {thread: "t", items: 1,
						prefix: fingerprint(q, c, h), reply: sha256.Sum256([]byte("yes"))}}
				}
				return nil
			})
			if err != nil || closed {
				t.Fatalf("last new thread closed=%v, err=%v", closed, err)
			}

			wantOutput := ""
			if tc == "pending" {
				q.Input = append(q.Input, json.RawMessage(`{"type":"function_call","call_id":"id","name":"read","arguments":"{}"}`),
					json.RawMessage(`{"type":"function_call_output","call_id":"id","output":"done"}`))
				wantOutput = "done"
			} else {
				// A successful probe does not start a thread or evict a checkpoint.
				if err := r.withServer(t.Context(), func(*rpc) error { return nil }); err != nil || closed {
					t.Fatalf("probe closed=%v, err=%v", closed, err)
				}
				q.Input = append(q.Input, turn.TextMessage("assistant", "yes"), turn.TextMessage("user", "next"))
				if tc == "edit" {
					q.Input[0] = turn.TextMessage("user", "changed")
				}
				if tc == "other" {
					q.Scope = strings.Repeat("b", 64)
				}
			}
			c, h, err = prepare(q)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "limit" {
				p.uses = maxProcessUses - 1
			}
			accepted := false
			err = r.withProcess(t.Context(), &q, c, h, func(s *rpc, output []string) error {
				accepted = s == p.rpc && strings.Join(output, "") == wantOutput
				s.pending = nil
				if tc != "limit" {
					delete(s.threads, q.Scope)
				}
				return nil
			})
			want := tc == "exact" || tc == "pending" || tc == "limit"
			if accepted != want || !closed || (want && err != nil) || (!want && err != turn.ErrUnavailable) {
				t.Fatalf("accepted=%v, closed=%v, err=%v", accepted, closed, err)
			}
		})
	}
}

// Exercise the full runner with one synthetic CLI thread. Starting another
// thread or replaying a turn would consume a mismatched RPC response.
func TestLongConversationLifetime(t *testing.T) {
	for name, last := range map[string]int{"cancel": 33, "hard_limit": 128} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CODEX_HOME", "")
			var responses bytes.Buffer
			responses.WriteString(`{"id":1,"result":{}}
{"id":2,"result":{"model":"m","thread":{"id":"t"}}}
`)
			for i := 1; i <= last; i++ {
				fmt.Fprintf(&responses, `{"id":%d,"result":{}}
{"id":%d,"result":{"turn":{"id":"u%d"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"u%[3]d","delta":"yes"}}
{"method":"item/completed","params":{"threadId":"t","turnId":"u%[3]d","item":{"type":"agentMessage","text":"yes"}}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"u%[3]d","status":"completed"}}}
`, 2*i+1, 2*i+2, i)
			}
			r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
			defer r.Close()
			r.slot.proc = &process{rpc: newRPC(io.Discard, &responses), cancel: func() {}, close: func() {}}
			q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64)}
			for i := 1; i <= last; i++ {
				q.Input = append(q.Input, turn.TextMessage("user", fmt.Sprint(i)))
				ctx, cancel := context.WithCancel(t.Context())
				path := new(telemetry.RunnerPath)
				var want error
				if i == last && name == "cancel" {
					want = context.Canceled
				}
				err := r.Run(turn.WithPath(ctx, path), q, func(turn.Event) error {
					if want != nil {
						cancel()
					}
					return want
				})
				cancel()
				if err != want || (i > 1 && path.Mode != "continue") || (r.slot.proc == nil) != (i == last) {
					t.Fatalf("lease %d: mode=%s retired=%v err=%v", i, path.Mode, r.slot.proc == nil, err)
				}
				if i == last && name == "hard_limit" && path.Decision != "process_limit" {
					t.Fatalf("last decision=%s", path.Decision)
				}
				q.Input = append(q.Input, turn.TextMessage("assistant", "yes"))
			}
		})
	}
}
