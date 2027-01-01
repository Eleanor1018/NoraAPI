package scheduler

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func mixedRunners() *Pool {
	p := New([]Seat{{ID: "s", Capacity: 2}}, []Worker{
		{ID: "plain", Seat: "s", Provider: "antigravity", Model: "m"},
		{ID: "mcp", Seat: "s", Provider: "antigravity", Model: "m", AntigravityMCP: true, RunnerRevision: 1},
	}, 2, time.Minute)
	listed := true
	for _, id := range []string{"plain", "mcp"} {
		p.ObserveRunner(id, &account.Snapshot{Login: account.Verified, CheckedAt: 1, Listed: &listed}, true)
	}
	p.SetPolicy("plain", Policy{Priority: 100, Weight: 1})
	return p
}

func TestCapabilityBeforeAffinityAndLoad(t *testing.T) {
	p := mixedRunners()
	if p.Supports("s", "m", ClaudeSDK) || p.Supports("s", "other", AntigravityMCP) || !p.Supports("s", "m", AntigravityMCP) {
		t.Fatal("incorrect route capabilities")
	}
	r := Routing{Seat: "s", Model: "m", Thread: "thread", Affinity: "thread"}
	var first telemetry.Record
	if err := p.Schedule(t.Context(), r, &first, nil, accept); err != nil || first.Backend != "plain" || first.Candidates != 2 {
		t.Fatal(err, first)
	}
	r.Require = AntigravityMCP
	var second telemetry.Record
	if err := p.Schedule(t.Context(), r, &second, nil, accept); err != nil || second.Backend != "mcp" || second.Candidates != 1 || second.AffinityMiss != "capability" || second.Affinity {
		t.Fatal(err, second)
	}
	p.Observe("mcp", false)
	var unavailable telemetry.Record
	if err := p.Schedule(t.Context(), r, &unavailable, nil, accept); err != turn.ErrUnavailable || unavailable.Backend != "" {
		t.Fatal("offline tool route spilled to text", err, unavailable)
	}
}

func TestQueuedToolCannotInheritChangedRegistration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := mixedRunners()
		r := Routing{Seat: "s", Model: "m", Require: AntigravityMCP}
		err := p.Schedule(t.Context(), r, nil, nil, func(id string) error {
			done := make(chan error, 1)
			go func() { done <- p.Schedule(t.Context(), r, nil, nil, accept) }()
			synctest.Wait()
			if p.Status().Queued != 1 || id != "mcp" {
				t.Fatal("tool skipped busy runner")
			}
			p.Drain(id, true)
			if got := <-done; got != turn.ErrUnavailable {
				t.Fatal("drain dispatched tool to a text replica", got)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		p.ChangeRunner("mcp", &Worker{RunnerRevision: 2, Model: "m"})
		if p.Supports("s", "m", AntigravityMCP) {
			t.Fatal("retired capability retained")
		}
	})
}
