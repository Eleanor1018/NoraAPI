package codex

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestFullProcessOnlyBorrowsExistingThreads(t *testing.T) {
	// Disable process launch so a rejected lease cannot touch a real profile.
	t.Setenv("CODEX_HOME", "")
	t.Run("threads", func(t *testing.T) { testLastNewThread(t, maxThreads-1, 1) })
	t.Run("uses", func(t *testing.T) { testLastNewThread(t, 0, rotateAfter-1) })
}

func testLastNewThread(t *testing.T, threads, uses int) {
	for _, tc := range []string{"exact", "edit", "other", "pending", "limit"} {
		t.Run(tc, func(t *testing.T) {
			q := turn.Request{Model: "m", Scope: strings.Repeat("a", 64),
				Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"read"}`)},
				Input: []json.RawMessage{turn.TextMessage("user", "first")}}
			c, h, err := prepare(q)
			if err != nil {
				t.Fatal(err)
			}
			r := Runner{offlineArgs: []string{"fixture"}}.WithReuse()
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
