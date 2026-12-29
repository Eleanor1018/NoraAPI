package scheduler

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestRoundRobinByProject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New([]Seat{{ID: "s", Capacity: 1}}, []Worker{{ID: "w", Seat: "s", Kind: API, Model: "m", Capacity: 1}}, 12, time.Minute)
		order := make(chan string, 12)
		release := make(chan struct{})
		start := func(ctx context.Context, name string) {
			go func() {
				r := Routing{Seat: "s", Model: "m", Project: name[:1], Thread: name}
				_ = p.Schedule(ctx, r, nil, nil, func(string) error {
					order <- name
					<-release
					return nil
				})
			}()
			synctest.Wait()
		}
		start(t.Context(), "A0")
		// Cancelling the front of a project backlog should immediately
		// transfer its next service slot to the first surviving request.
		abandoned, drop := context.WithCancel(t.Context())
		start(abandoned, "Ax")
		start(abandoned, "Ay")
		for _, name := range []string{"A1", "A2", "A3"} {
			start(t.Context(), name)
		}
		drop()
		synctest.Wait()
		for _, name := range []string{"B1", "B2", "C1", "C2"} {
			start(t.Context(), name)
		}
		ctx, cancel := context.WithCancel(t.Context())
		start(ctx, "D1")
		cancel()
		synctest.Wait()
		if p.Status().Queued != 7 {
			t.Fatal("cancelled waiter still queued")
		}
		close(release)
		synctest.Wait()
		close(order)
		var got []string
		for id := range order {
			got = append(got, id)
		}
		if !slices.Equal(got, []string{"A0", "B1", "C1", "A1", "B2", "C2", "A2", "A3"}) {
			t.Fatal(got)
		}
		if p.Status().Queued != 0 || p.Status().Seats[0].Active != 0 {
			t.Fatal("leaked queued work")
		}
	})
}
