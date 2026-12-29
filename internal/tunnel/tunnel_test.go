package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type echo struct {
	stopped chan struct{}
	want    string
}

func (e echo) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	if req.Instructions == "follow-up" {
		return emit(turn.Event{Delta: "ok"})
	}
	defer close(e.stopped)
	if req.Instructions != e.want {
		return turn.ErrInvalid
	}
	if err := emit(turn.Event{Delta: "first"}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReverseStream(t *testing.T) {
	t.Run("negotiated", func(t *testing.T) { checkReverseStream(t, true) })
	t.Run("legacy", func(t *testing.T) { checkReverseStream(t, false) })
}

func checkReverseStream(t *testing.T, negotiated bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	link := new(Link)
	id := worker.Identity{ID: "host", Model: "m", Seat: "s"}
	c := worker.Client{Identity: id, Secret: "key", URL: "https://runner.invalid", Transport: link}
	ready := make(chan struct{}, 1)
	var upgrades atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/runners/host/connect" || r.Header.Get("Authorization") != "Bearer key" {
			w.WriteHeader(401)
			return
		}
		upgrades.Add(1)
		if !negotiated {
			// The gateway sees an old runner's offer and the runner sees
			// an old gateway's response (no selected subprotocol).
			r.Header.Del("Sec-WebSocket-Protocol")
		}
		link.Accept(w, r, func(ctx context.Context, transport http.RoundTripper) bool {
			pinned := c
			pinned.Transport = transport
			return pinned.Healthy(ctx)
		}, func(ok bool) {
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
	var prefix strings.Builder
	for i := range 480 {
		fmt.Fprintf(&prefix, "sample %03d: shared data %03d\n", i, i%37)
	}
	runner := echo{stopped, prefix.String()}
	go func() { done <- Connect(ctx, server.URL, id.ID, c.Secret, worker.Handler(id, c.Secret, runner)) }()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("registration timed out")
	case err := <-done:
		t.Fatal(err)
	}
	original := link.conn.Load()
	call, stop := context.WithCancel(ctx)
	defer stop()
	client := c
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.GetBody == nil {
			t.Fatal("worker.Client did not supply a buffered turn")
		}
		resp, err := link.RoundTrip(r)
		if err == nil {
			wire := resp.Request
			t.Logf("turn JSON %d bytes, transmitted body %d bytes", r.ContentLength, wire.ContentLength)
			if negotiated {
				if wire.Header.Get("Content-Encoding") != "gzip" || wire.ContentLength >= r.ContentLength {
					t.Error("expected a smaller compressed request")
				}
			} else if wire.Header.Get("Content-Encoding") != "" || wire.ContentLength != r.ContentLength {
				t.Error("changed request without negotiation")
			}
		}
		return resp, err
	})
	var data string
	err := client.Run(call, turn.Request{Model: "m", Instructions: runner.want}, func(e turn.Event) error {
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
	// Resetting one stream must leave the shared HTTP/2 transport usable.
	// Exercise serial turns after the overlapping probe and cancellation.
	for i := range 10 {
		data = ""
		err := c.Run(ctx, turn.Request{Model: "m", Instructions: "follow-up"}, func(e turn.Event) error {
			data += e.Delta
			return nil
		})
		if err != nil || data != "ok" || link.conn.Load() != original || upgrades.Load() != 1 {
			t.Fatalf("follow-up %d: upgrades=%d data=%q err=%v", i, upgrades.Load(), data, err)
		}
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

func TestReconnectAndRejectMismatchedIdentity(t *testing.T) {
	for _, mismatch := range []string{"seat", "models"} {
		t.Run(mismatch, func(t *testing.T) { checkReconnect(t, mismatch) })
	}
}

func checkReconnect(t *testing.T, mismatch string) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	id := worker.Identity{ID: "home", Seat: "s", Model: "m"}
	const token = "example"
	link := new(Link)
	result := make(chan bool, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		link.Accept(w, r, func(ctx context.Context, transport http.RoundTripper) bool {
			c := worker.Client{Identity: id, URL: "https://runner.invalid", Secret: token, Transport: transport}
			ok := c.Healthy(ctx)
			select {
			case result <- ok:
			case <-ctx.Done():
			}
			return ok
		}, func(bool) {})
	}))
	defer server.Close()
	wrong := id
	if mismatch == "models" {
		id.Model, wrong.Model = "", ""
		id.Models, wrong.Models = []string{"m", "n"}, []string{"m", "n", "extra"}
	} else {
		wrong.Seat = "other"
	}
	var attempts atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity := id
		if attempts.Add(1) == 1 {
			identity = wrong
		}
		worker.Handler(identity, token, echo{}).ServeHTTP(w, r)
	})
	go Connect(ctx, server.URL, id.ID, token, handler)
	for _, want := range []bool{false, true} {
		select {
		case got := <-result:
			if got != want {
				t.Fatalf("identity verification got %v want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatal("failed to reconnect")
		}
	}
}

func TestDroppedTunnelRejoinsOnFirstRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	id := worker.Identity{ID: "host", Model: "m", Seat: "s"}
	link := new(Link)
	client := worker.Client{Identity: id, Secret: "key", URL: "https://runner.invalid", Transport: link}
	events := make(chan bool, 4)
	var attempts atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		link.Accept(w, r, func(ctx context.Context, transport http.RoundTripper) bool {
			pinned := client
			pinned.Transport = transport
			return pinned.Healthy(ctx)
		}, func(online bool) {
			select {
			case events <- online:
			case <-ctx.Done():
			}
		})
	}))
	// Drop the actual TCP connection. Closing one HTTP/2 stream would
	// exercise cancellation, not transport loss.
	first := make(chan net.Conn, 1)
	server.Config.ConnState = func(c net.Conn, state http.ConnState) {
		if state == http.StateHijacked && attempts.Load() == 1 {
			first <- c
		}
	}
	server.Start()
	defer server.Close()
	go Connect(ctx, server.URL, id.ID, client.Secret, worker.Handler(id, client.Secret, echo{}))
	wait := func(want bool) {
		t.Helper()
		select {
		case ok := <-events:
			if ok != want || (link.conn.Load() != nil) != want {
				t.Fatalf("expected online=%t, got %t", want, ok)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for online=%t, attempts=%d", want, attempts.Load())
		}
	}
	wait(true)
	start := time.Now()
	select {
	case conn := <-first:
		conn.Close()
	case <-ctx.Done():
		t.Fatal("no upgraded connection")
	}
	wait(false)
	t.Logf("withdrew dead tunnel after %v", time.Since(start))
	wait(true)
	t.Logf("replacement healthy after %v, attempts=%d", time.Since(start), attempts.Load())
	if attempts.Load() != 2 || !client.Healthy(ctx) {
		t.Fatal("missed the first reconnect")
	}
}
