package scheduler

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func waitingTool(t *testing.T) (*Pool, Routing) {
	t.Helper()
	p := mixedRunners()
	p.Extend(nil, []Worker{{ID: "other", Seat: "s", Model: "m", Provider: "antigravity", AntigravityMCP: true}})
	listed := true
	p.ObserveRunner("other", &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: &listed}, true)
	var id string
	r := Routing{Seat: "s", Model: "m", Thread: "scope", Affinity: "scope", Require: AntigravityMCP, CallID: &id}
	err := p.Schedule(t.Context(), r, nil, nil, func(worker string) error {
		if worker != "mcp" {
			t.Fatal(worker)
		}
		id = "private-call"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.CallID = nil
	r.ResultID = id
	return p, r
}

func TestToolReturnStaysOnEmittingRegistration(t *testing.T) {
	p, r := waitingTool(t)
	wrong := r
	wrong.Thread = "other-scope"
	if err := p.Schedule(t.Context(), wrong, nil, nil, accept); err != turn.ErrInvalid {
		t.Fatal("foreign result accepted", err)
	}
	p.Drain("mcp", true)
	if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrUnavailable {
		t.Fatal("result spilled onto idle replica", err)
	}
	if err := p.Run(t.Context(), "s", "m", "scope", accept); err != nil {
		t.Fatal("text affinity change", err)
	}
	p.Drain("mcp", false)
	if err := p.Schedule(t.Context(), r, nil, func(string) error { return turn.ErrInvalid }, accept); err != turn.ErrInvalid {
		t.Fatal(err)
	}
	var rec telemetry.Record
	if err := p.Schedule(t.Context(), r, &rec, nil, accept); err != nil || rec.Backend != "mcp" || rec.Selection != "handoff" || rec.Candidates != 1 {
		t.Fatal(err, rec)
	}
	if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrInvalid {
		t.Fatal("duplicate reply", err)
	}
}

func TestHandoffExpiryAndRotation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, r := waitingTool(t)
		if err := p.Schedule(t.Context(), r, nil, func(string) error { time.Sleep(16 * time.Second); return nil }, accept); err != turn.ErrInvalid {
			t.Fatal("expired while authorizing", err)
		}
		p, r = waitingTool(t)
		p.Drain("mcp", true)
		p.ChangeRunner("mcp", &Worker{Model: "m", RunnerRevision: 2, AntigravityMCP: true})
		p.Drain("mcp", false)
		listed := true
		p.ObserveRunner("mcp", &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: &listed}, true)
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrModel {
			t.Fatal("rotated registration accepted old reply", err)
		}
	})
}

func TestCodexHistoryAndBusyHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := pool(2)
		r := Routing{Seat: "a", Model: "m", Thread: "scope", Affinity: "scope", ResultID: "unknown"}
		var id string
		r.CallID = &id
		if err := p.Schedule(t.Context(), r, nil, nil, func(string) error { id = "actual"; return nil }); err != nil {
			t.Fatal("stateless history", err)
		}
		r.CallID = nil
		r.ResultID = id
		done := make(chan error, 1)
		var rec telemetry.Record
		p.SetPolicy("a1", Policy{Weight: 1, Priority: 1})
		err := p.Run(t.Context(), "a", "m", "busy", func(string) error {
			go func() { done <- p.Schedule(t.Context(), r, &rec, nil, accept) }()
			synctest.Wait()
			if p.Status().Queued != 1 {
				t.Fatal("busy result moved to peer")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil || rec.Backend != "a1" || rec.Selection != "handoff" || !rec.Affinity {
			t.Fatal(err, rec)
		}
	})
}

func TestSuspendedRunnerDoesNotBlockItsReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, r := waitingTool(t)
		fresh := r
		fresh.ResultID = ""
		var rec telemetry.Record
		if err := p.Schedule(t.Context(), fresh, &rec, nil, accept); err != nil || rec.Backend != "other" || rec.AffinityMiss != "busy" {
			t.Fatal("fresh dispatch", err, rec)
		}
		p.Drain("other", true)
		if err := p.Schedule(t.Context(), fresh, nil, nil, accept); err != turn.ErrBusy || p.Status().Queued != 0 {
			t.Fatal("fresh request blocked reply", err)
		}
		if _, finish := p.TryModelCheck("mcp", "m", 1); finish != nil {
			t.Fatal("model check during suspended tool")
		}
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != nil {
			t.Fatal(err)
		}
		if err := p.Schedule(t.Context(), fresh, nil, nil, accept); err != nil {
			t.Fatal("slot remained reserved after result", err)
		}
		p, r = waitingTool(t)
		p.Drain("other", true)
		time.Sleep(16 * time.Second)
		if err := p.Schedule(t.Context(), fresh, nil, nil, accept); err != nil {
			t.Fatal("expired CLI left reserved", err)
		}
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrInvalid {
			t.Fatal("expired return", err)
		}
	})
}

func TestReplyQueuedBeforeCallRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := mixedRunners()
		p.limit = 3
		var call string
		request := Routing{Seat: "s", Model: "m", Thread: "scope", Affinity: "scope", Require: AntigravityMCP, CallID: &call}
		var done [3]chan error
		var records [3]telemetry.Record
		err := p.Schedule(t.Context(), request, nil, nil, func(string) error {
			call = "actual"
			// A fast client may send a reply while the terminal frame is
			// still flushing. Queue a forged ID first, then race a replay.
			for i, id := range []string{"forged", call, call} {
				reply := request
				reply.CallID, reply.ResultID = nil, id
				done[i] = make(chan error, 1)
				go func() { done[i] <- p.Schedule(t.Context(), reply, &records[i], nil, accept) }()
				synctest.Wait()
			}
			if p.Status().Queued != 3 {
				t.Fatal("reply bypassed the active thread")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []error{turn.ErrInvalid, nil, turn.ErrInvalid} {
			if got := <-done[i]; got != want || (records[i].Backend == "mcp") != (want == nil) {
				t.Fatal(i, got, records[i])
			}
		}
		if status := p.Status(); status.Queued != 0 || status.Seats[0].Active != 0 {
			t.Fatal("leaked queued reply")
		}
	})
}

func TestRejectedCheckpointPreservesOnlyOriginalWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, r := waitingTool(t)
		time.Sleep(12 * time.Second)
		reject := func(string) error { return turn.ErrInvalid }
		if err := p.Schedule(t.Context(), r, nil, nil, reject); err != turn.ErrInvalid {
			t.Fatal(err)
		}
		if _, finish := p.TryModelCheck("mcp", "m", 1); finish != nil {
			t.Fatal("rejection released the suspended slot")
		}
		time.Sleep(4 * time.Second)
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrInvalid {
			t.Fatal("rejection extended the tool deadline", err)
		}

		p, r = waitingTool(t)
		lost := func(string) error { return turn.ErrUnavailable }
		if err := p.Schedule(t.Context(), r, nil, nil, lost); err != turn.ErrUnavailable {
			t.Fatal(err)
		}
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrInvalid {
			t.Fatal("ambiguous delivery allowed a replay", err)
		}
	})
}

// Codex can reconstruct a turn from a new client request containing the
// full history. No request is ever resent by the scheduler itself.
func TestCodexExplicitHistoryRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, failure := range []error{turn.ErrBusy, turn.ErrUnavailable, nil} {
			p := pool(2)
			r := Routing{Seat: "a", Model: "m", Thread: "scope", Affinity: "scope", CallID: new(string)}
			if err := p.Schedule(t.Context(), r, nil, nil, func(string) error {
				*r.CallID = "original"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			r.ResultID, r.CallID = *r.CallID, nil
			var rec telemetry.Record
			if failure != nil {
				count := 0
				err := p.Schedule(t.Context(), r, nil, nil, func(string) error {
					count++
					return failure
				})
				if err != failure || count != 1 {
					t.Fatal("unexpected replay", err, count)
				}
			} else {
				time.Sleep(16 * time.Second)
			}
			p.Drain("a1", true)
			if err := p.Schedule(t.Context(), r, &rec, nil, accept); err != nil || rec.Backend != "a2" || rec.Selection == "handoff" {
				t.Fatal("blocked explicit Codex history", failure, err, rec)
			}
		}
	})
}

func TestCancelledToolFrameReservesRunnerWithoutPublishing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := mixedRunners()
		p.Extend(nil, []Worker{{ID: "other", Seat: "s", Model: "m", Provider: "antigravity", AntigravityMCP: true}})
		listed := true
		p.ObserveRunner("other", &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: &listed}, true)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := Routing{Seat: "s", Model: "m", Thread: "scope", Affinity: "scope", Require: AntigravityMCP, CallID: new(string)}
		err := p.Schedule(ctx, r, nil, nil, func(id string) error {
			if id != "mcp" {
				t.Fatal(id)
			}
			*r.CallID = "undelivered"
			cancel()
			return ctx.Err()
		})
		if err != context.Canceled {
			t.Fatal(err)
		}
		r.ResultID, r.CallID = *r.CallID, nil
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrInvalid {
			t.Fatal("published an incomplete call", err)
		}
		r.ResultID = ""
		var rec telemetry.Record
		if err := p.Schedule(t.Context(), r, &rec, nil, accept); err != nil || rec.Backend != "other" {
			t.Fatal("leased a potentially suspended runner", err, rec.Backend)
		}
		p.Drain("other", true)
		time.Sleep(16 * time.Second)
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != nil {
			t.Fatal("cancelled handoff leaked", err)
		}
	})
}

func TestSequentialHandoffsRenewOnlyTheNewCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, r := waitingTool(t)
		for _, next := range []string{"second", "third"} {
			time.Sleep(11 * time.Second)
			r.CallID = new(string)
			if err := p.Schedule(t.Context(), r, nil, nil, func(worker string) error {
				if worker != "mcp" {
					t.Fatal("leaked result", worker)
				}
				*r.CallID = next
				return nil
			}); err != nil {
				t.Fatal("failed to advance", err)
			}
			r.CallID = nil
			if err := p.Schedule(t.Context(), r, nil, nil, accept); err != turn.ErrInvalid {
				t.Fatal("old receipt was reusable", err)
			}
			r.PriorCalls = append(r.PriorCalls, r.ResultID)
			r.ResultID = next
		}

		for _, prior := range [][]string{nil, {"second", "private-call"}, {"fake", "second"}, {"private-call", "fake"}} {
			bad := r
			bad.PriorCalls = prior
			if err := p.Schedule(t.Context(), bad, nil, nil, accept); err != turn.ErrInvalid {
				t.Fatal("invalid call prefix reached Runner", prior, err)
			}
		}
		time.Sleep(10 * time.Second)
		if err := p.Schedule(t.Context(), r, nil, nil, accept); err != nil {
			t.Fatal("lost final handoff", err)
		}
	})
}
