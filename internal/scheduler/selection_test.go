package scheduler

import (
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func selection(t *testing.T, p *Pool, session string) telemetry.Record {
	t.Helper()
	record := telemetry.Record{Outcome: telemetry.Completed}
	if err := p.RunObserved(t.Context(), "a", "m", session, &record, accept); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestPriorityReserveAndAffinity(t *testing.T) {
	p := pool(2)
	p.SetPolicy("a2", Policy{Priority: 10, Weight: 1, ReservePercent: 5})
	if got := selection(t, p, "same"); got.Backend != "a2" || got.Selection != "priority" {
		t.Fatal(got)
	}
	used := 97
	p.ObserveRunner("a2", &account.Snapshot{Login: account.Verified, CheckedAt: time.Now().Unix(), Primary: &account.Window{Used: &used}}, true)
	if got := selection(t, p, "new"); got.Backend != "a1" || got.Selection != "quota" {
		t.Fatal(got)
	}
	if got := selection(t, p, "same"); got.Backend != "a2" || got.Selection != "affinity" || !got.Affinity {
		t.Fatal(got)
	}
	p.Drain("a2", true)
	if got := selection(t, p, "same"); got.Backend != "a1" || got.AffinityMiss != "draining" || got.Selection != "only" {
		t.Fatal(got)
	}
	p.Drain("a2", false)
	p.Observe("a1", false)
	if got := selection(t, p, "same"); got.Backend != "a2" || got.AffinityMiss != "offline" {
		t.Fatal(got)
	}
}

func TestWeightsArePerRoute(t *testing.T) {
	p := New([]Seat{{ID: "a", Capacity: 2}}, []Worker{
		{ID: "a1", Kind: API, Seat: "a", Model: "m", Models: []string{"m", "n"}},
		{ID: "a2", Kind: API, Seat: "a", Model: "m", Models: []string{"m", "n"}},
	}, 0, time.Second)
	p.SetPolicy("a2", Policy{Weight: 3})
	var counts [2]int
	for range 100 {
		for i, model := range []string{"m", "n"} {
			rec := telemetry.Record{Outcome: telemetry.Completed}
			if err := p.RunObserved(t.Context(), "a", model, "", &rec, accept); err != nil || rec.Selection != "weight" {
				t.Fatal(err, rec)
			}
			if rec.Backend == "a2" {
				counts[i]++
			}
		}
	}
	if counts != [2]int{75, 75} {
		t.Fatal(counts)
	}
}

func TestAffinityAfterChange(t *testing.T) {
	spec := Worker{ID: "first", Seat: "a", Kind: API, Model: "m", Version: 1}
	p := New([]Seat{{ID: "a", Capacity: 2}}, []Worker{spec}, 0, time.Second)
	if err := p.Run(t.Context(), "a", "m", "same", func(string) error {
		spec.Version++
		p.ReplaceAPI(spec, true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := selection(t, p, "same"); got.Affinity || got.AffinityMiss != "changed" {
		t.Fatal(got)
	}
	if got := selection(t, p, "same"); !got.Affinity || got.AffinityMiss != "" {
		t.Fatal(got)
	}
}

func TestPrioritySpillover(t *testing.T) {
	p := pool(2)
	p.SetPolicy("a2", Policy{Weight: 1, Priority: 20})
	selection(t, p, "bound")
	if err := p.Run(t.Context(), "a", "m", "other", func(id string) error {
		got := selection(t, p, "bound")
		if id != "a2" || got.Backend != "a1" || got.AffinityMiss != "busy" {
			t.Fatal(id, got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestThreadAndAffinityAreIndependent(t *testing.T) {
	p := pool(2)
	p.limit = 0
	routing := Routing{Seat: "a", Model: "m", Thread: "serial", Affinity: "preferred"}
	var first telemetry.Record
	err := p.Schedule(t.Context(), routing, &first, nil, func(id string) error {
		other := routing
		other.Affinity = "another"
		if p.Schedule(t.Context(), other, nil, nil, accept) == nil {
			t.Fatal("changing affinity bypassed serialization")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	routing.Thread = "next"
	var reuse telemetry.Record
	if err := p.Schedule(t.Context(), routing, &reuse, nil, func(string) error {
		other := routing
		other.Thread = "parallel"
		var rec telemetry.Record
		if err := p.Schedule(t.Context(), other, &rec, nil, accept); err != nil || rec.Backend == first.Backend || rec.AffinityMiss != "busy" {
			t.Fatal("affinity serialized independent threads", err, rec)
		}
		return nil
	}); err != nil || !reuse.Affinity || reuse.Backend != first.Backend {
		t.Fatal(err, reuse)
	}
	routing.Affinity = ""
	var fresh telemetry.Record
	if err := p.Schedule(t.Context(), routing, &fresh, nil, accept); err != nil || fresh.Affinity {
		t.Fatal("missing affinity inherited thread")
	}
}
