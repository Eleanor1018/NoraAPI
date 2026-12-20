package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type runFunc func(context.Context, turn.Request, turn.Emit) error

func (fn runFunc) Run(ctx context.Context, r turn.Request, e turn.Emit) error { return fn(ctx, r, e) }
func TestPinnedStream(t *testing.T) {
	id := Identity{"pod", "seat", "m"}
	s := httptest.NewServer(Handler(id, "worker-key", runFunc(func(ctx context.Context, req turn.Request, e turn.Emit) error {
		if err := e(turn.Event{Delta: "a"}); err != nil {
			return err
		}
		return turn.ErrQuota
	})))
	defer s.Close()
	c := Client{Identity: id, URL: s.URL, Secret: "other"}
	if c.Healthy(t.Context()) {
		t.Fatal("accepted wrong credential")
	}
	c.Secret = "worker-key"
	c.Seat = "different"
	if c.Healthy(t.Context()) {
		t.Fatal("accepted wrong seat")
	}
	c.Seat = id.Seat
	if !c.Healthy(t.Context()) {
		t.Fatal("probe failed")
	}
	var result string
	err := c.Run(t.Context(), turn.Request{Model: "m"}, func(e turn.Event) error { result += e.Delta; return nil })
	if err != turn.ErrQuota || result != "a" {
		t.Fatal(result, err)
	}
}
func TestStreamCancellation(t *testing.T) {
	stopped := make(chan struct{})
	id := Identity{"pod", "seat", "m"}
	s := httptest.NewServer(Handler(id, "worker-key", runFunc(func(ctx context.Context, req turn.Request, e turn.Emit) error {
		defer close(stopped)
		if err := e(turn.Event{Delta: "x"}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})))
	defer s.Close()
	c := Client{Identity: id, URL: s.URL, Secret: "worker-key"}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := c.Run(ctx, turn.Request{Model: "m"}, func(e turn.Event) error {
		if err := c.Run(ctx, turn.Request{Model: "m"}, nil); err != turn.ErrBusy {
			t.Error(err)
		}
		cancel()
		return ctx.Err()
	})
	if err != context.Canceled {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("runner did not stop")
	}
}
func TestRejectTruncatedStream(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"event":{"delta":"a"}}`))
	}))
	defer s.Close()
	c := Client{URL: s.URL}
	if err := c.Run(t.Context(), turn.Request{}, func(turn.Event) error { return nil }); err != turn.ErrUnavailable {
		t.Fatal(err)
	}
}

func TestHeartbeatStopsBeforeTerminalFrame(t *testing.T) {
	ping := make(chan struct{}, 1)
	err := withHeartbeat(t.Context(), time.Millisecond, func(emit turn.Emit) error {
		select {
		case <-ping:
			return emit(turn.Event{Delta: "ok"})
		case <-time.After(time.Second):
			t.Fatal("no ping")
		}
		return nil
	}, func(e turn.Event) error {
		if e.KeepAlive {
			select {
			case ping <- struct{}{}:
			default:
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
