package scheduler

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func TestComparableFirstContent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New([]Seat{{ID: "s", Capacity: 2}}, []Worker{
			{ID: "a", Seat: "s", Models: []string{"m", "n"}, RunnerRevision: 1},
			{ID: "b", Seat: "s", Models: []string{"m", "n"}, RunnerRevision: 1},
		}, 1, time.Minute)
		for _, id := range []string{"a", "b"} {
			p.ObserveRunner(id, &account.Snapshot{Login: account.Verified, CheckedAt: 1}, true)
		}
		base := Routing{Seat: "s", Model: "m", Workload: Workload{Protocol: "responses", Stream: true}}
		run := func(r Routing, latency time.Duration, want string) telemetry.Record {
			t.Helper()
			rec := telemetry.Record{StartedAt: time.Now(), Protocol: r.Workload.Protocol, Stream: r.Workload.Stream, Status: 200, Transport: "complete", Outcome: telemetry.Completed}
			if err := p.Schedule(t.Context(), r, &rec, func(id string) error {
				if id == "b" {
					// Delayed admission must not penalize the faster instance.
					time.Sleep(2 * time.Second)
				}
				return nil
			}, func(string) error {
				if latency >= 0 {
					time.Sleep(latency)
					rec.MarkContent()
				}
				return nil
			}); err != nil || rec.Selection != want {
				t.Fatalf("want %s, got %+v, err %v", want, rec, err)
			}
			return rec
		}
		for i := 0; i < 3; i++ {
			if run(base, time.Second, "load").Backend != "a" {
				t.Fatal("lost least-used balance")
			}
			wait := 100 * time.Millisecond
			if i == 1 {
				wait = 3 * time.Second
			}
			if run(base, wait, "load").Backend != "b" {
				t.Fatal("lost least-used balance")
			}
		}
		for _, vary := range []func(*Routing){
			func(r *Routing) { r.Model = "n" },
			func(r *Routing) { r.Workload.Protocol = "anthropic" },
			func(r *Routing) { r.Workload.Stream = false },
			func(r *Routing) { r.Workload.Tools = true },
			func(r *Routing) { r.Workload.Size++ },
			func(r *Routing) { r.Workload.Options[0]++ },
		} {
			other := base
			vary(&other)
			run(other, -1, "load")
		}
		if got := run(base, -1, "latency"); got.Backend != "b" {
			t.Fatal(got)
		}
		p.SetPolicy("a", Policy{Priority: 1, Weight: 1})
		bound := base
		bound.Thread, bound.Affinity = "thread", "thread"
		if got := run(bound, -1, "priority"); got.Backend != "a" {
			t.Fatal(got)
		}
		p.SetPolicy("a", Policy{Weight: 2})
		run(base, -1, "weight")
		p.SetPolicy("a", Policy{Weight: 1})
		if got := run(bound, -1, "affinity"); got.Backend != "a" {
			t.Fatal(got)
		}
		time.Sleep(sampleLifetime + time.Second)
		run(base, -1, "load")
	})
}

func TestIgnoreUnusableFirstContent(t *testing.T) {
	p := pool(2)
	r := Routing{Seat: "a", Model: "m", Workload: Workload{Protocol: "responses"}}
	for _, corrupt := range []func(*telemetry.Record){
		func(rec *telemetry.Record) { rec.Outcome = telemetry.Failed },
		func(rec *telemetry.Record) { rec.Status = 502 },
		func(rec *telemetry.Record) { rec.FirstMS = nil },
		func(rec *telemetry.Record) { rec.Transport = "cancelled" },
		func(rec *telemetry.Record) { rec.Stream = true },
	} {
		rec := telemetry.Record{StartedAt: time.Now(), Protocol: r.Workload.Protocol, Status: 200, Outcome: telemetry.Completed, Transport: "complete"}
		if err := p.Schedule(t.Context(), r, &rec, nil, func(string) error {
			rec.MarkContent()
			corrupt(&rec)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if p.latency.Len() != 0 {
		t.Fatal("failed, cancelled or incomparable samples retained")
	}
}
