package tunnel

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type echo struct{ stopped chan struct{} }

func (e echo) Run(ctx context.Context, _ turn.Request, emit turn.Emit) error {
	defer close(e.stopped)
	if err := emit(turn.Event{Delta: "first"}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestReverseStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	link := new(Link)
	id := worker.Identity{ID: "host", Model: "m", Seat: "s"}
	c := worker.Client{Identity: id, Secret: "key", URL: "https://runner.invalid", Transport: link}
	ready := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/runners/host/connect" || r.Header.Get("Authorization") != "Bearer key" {
			w.WriteHeader(401)
			return
		}
		link.Accept(w, r, c.Healthy, func(ok bool) {
			if ok {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		})
	}))
	defer server.Close()
	stopped := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- Connect(ctx, server.URL, id.ID, c.Secret, worker.Handler(id, c.Secret, echo{stopped})) }()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("registration timed out")
	case err := <-done:
		t.Fatal(err)
	}
	call, stop := context.WithCancel(ctx)
	defer stop()
	var data string
	err := c.Run(call, turn.Request{Model: "m"}, func(e turn.Event) error {
		data = e.Delta
		if !c.Healthy(ctx) {
			t.Error("probe blocked during execution")
		}
		stop()
		return call.Err()
	})
	if !errors.Is(err, context.Canceled) || data != "first" {
		t.Fatalf("got %q, %v", data, err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("cancel not propagated")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not stop")
	}
}

func TestRejectInsecureOrigin(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	for _, u := range []string{"http://public.example", "http://localhost", "https://user@example.org", "https://example.org/?a", "https://example.org/path"} {
		if Connect(ctx, u, "host", "token", http.NotFoundHandler()) == nil {
			t.Fatal("accepted", u)
		}
	}
}
