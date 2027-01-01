package worker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type runFunc func(context.Context, turn.Request, turn.Emit) error

func (fn runFunc) Run(ctx context.Context, r turn.Request, e turn.Emit) error { return fn(ctx, r, e) }
func TestPinnedStream(t *testing.T) {
	id := Identity{ID: "pod", Seat: "seat", Model: "m"}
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
	id := Identity{ID: "pod", Seat: "seat", Model: "m"}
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
	c := Client{Identity: Identity{ID: "pod", Seat: "seat", Model: "m"}, URL: s.URL}
	if err := c.Run(t.Context(), turn.Request{Model: "m"}, func(turn.Event) error { return nil }); err != turn.ErrUnavailable {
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

func TestSuccessorWaitsForCanceledCLI(t *testing.T) {
	id := Identity{ID: "pod", Seat: "s", Model: "m"}
	release := make(chan struct{})
	cleaning := make(chan struct{})
	s := httptest.NewServer(Handler(id, "key", runFunc(func(ctx context.Context, _ turn.Request, emit turn.Emit) error {
		select {
		case <-cleaning:
			select {
			case <-release:
				return nil
			default:
				t.Error("overlapping CLI calls")
				return turn.ErrBusy
			}
		default:
		}
		if err := emit(turn.Event{Delta: "hi"}); err != nil {
			return err
		}
		<-ctx.Done()
		close(cleaning)
		<-release
		return ctx.Err()
	})))
	defer s.Close()
	c := Client{Identity: id, URL: s.URL, Secret: "key"}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	first, stop := context.WithCancel(ctx)
	defer stop()
	_ = c.Run(first, turn.Request{Model: "m"}, func(turn.Event) error { stop(); return context.Canceled })
	select {
	case <-cleaning:
	case <-ctx.Done():
		close(release)
		t.Fatal("cancellation not propagated")
	}
	time.AfterFunc(75*time.Millisecond, func() { close(release) })
	if err := c.Run(ctx, turn.Request{Model: "m"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestProbeProvider(t *testing.T) {
	id := Identity{ID: "pod", Seat: "seat", Model: "m"}
	srv := httptest.NewServer(Handler(id, "secret", nil))
	defer srv.Close()
	c := Client{Identity: id, URL: srv.URL, Secret: "secret"}
	c.Provider = "codex"
	if !c.Healthy(t.Context()) {
		t.Fatal("legacy Codex runner unavailable")
	}
	c.Provider = "claude"
	if c.Healthy(t.Context()) {
		t.Fatal("admitted wrong CLI provider")
	}
}

func i64(v int64) *int64 { return &v }

func sameInt64(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameUsage(a, b *telemetry.Usage) bool {
	if a == nil || b == nil {
		return a == b
	}
	return sameInt64(a.Input, b.Input) && sameInt64(a.Output, b.Output) &&
		sameInt64(a.Total, b.Total) && sameInt64(a.Cached, b.Cached)
}

func TestUsageForwarding(t *testing.T) {
	id := Identity{ID: "pod", Seat: "seat", Model: "m"}

	t.Run("success_with_zero_cached", func(t *testing.T) {
		want := &telemetry.Usage{Input: i64(100), Output: i64(25), Total: i64(125), Cached: i64(0)}
		s := httptest.NewServer(Handler(id, "key", runFunc(func(ctx context.Context, req turn.Request, emit turn.Emit) error {
			if err := emit(turn.Event{Delta: "a"}); err != nil {
				return err
			}
			return emit(turn.Event{Usage: want})
		})))
		defer s.Close()
		c := Client{Identity: id, URL: s.URL, Secret: "key"}
		var events []turn.Event
		if err := c.Run(t.Context(), turn.Request{Model: "m"}, func(e turn.Event) error {
			events = append(events, e)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(events) != 2 || events[0].Delta != "a" || events[0].Usage != nil ||
			events[1].Delta != "" || events[1].Call != nil || events[1].KeepAlive || !sameUsage(events[1].Usage, want) {
			t.Fatalf("unexpected events: %+v", events)
		}
	})

	t.Run("partial_usage_with_quota_error", func(t *testing.T) {
		want := &telemetry.Usage{Input: i64(40)}
		s := httptest.NewServer(Handler(id, "key", runFunc(func(ctx context.Context, req turn.Request, emit turn.Emit) error {
			if err := emit(turn.Event{Delta: "a"}); err != nil {
				return err
			}
			if err := emit(turn.Event{Usage: want}); err != nil {
				return err
			}
			return turn.ErrQuota
		})))
		defer s.Close()
		c := Client{Identity: id, URL: s.URL, Secret: "key"}
		var out string
		var got *telemetry.Usage
		err := c.Run(t.Context(), turn.Request{Model: "m"}, func(e turn.Event) error {
			if e.Usage != nil {
				got = e.Usage
			}
			out += e.Delta
			return nil
		})
		if err != turn.ErrQuota || out != "a" || !sameUsage(got, want) {
			t.Fatalf("got out=%q usage=%+v err=%v", out, got, err)
		}
	})

	t.Run("sanitize_and_split_wire_frames", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(
				`{"event":{"usage":{}}}` + "\n" +
					`{"event":{"usage":{"input_tokens":-5}}}` + "\n" +
					`{"event":{"delta":"hi","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"cached_tokens":null}}}` + "\n" +
					`{"event":{"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":-1,"cached_tokens":-2}}}` + "\n" +
					`{"end":"ok"}` + "\n",
			))
		}))
		defer s.Close()
		c := Client{Identity: Identity{ID: "pod", Seat: "seat", Model: "m"}, URL: s.URL}
		var events []turn.Event
		if err := c.Run(t.Context(), turn.Request{Model: "m"}, func(e turn.Event) error {
			events = append(events, e)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		want1 := &telemetry.Usage{Input: i64(10), Output: i64(5), Total: i64(15)}
		want2 := &telemetry.Usage{Input: i64(10), Output: i64(5)}
		if len(events) != 3 || events[1].Delta != "hi" || events[1].Usage != nil ||
			events[0].Delta != "" || !sameUsage(events[0].Usage, want1) ||
			events[2].Delta != "" || !sameUsage(events[2].Usage, want2) {
			t.Fatalf("unexpected events: %+v", events)
		}
	})

	t.Run("truncated_stream_after_usage", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"event":{"usage":{"input_tokens":10}}}` + "\n"))
		}))
		defer s.Close()
		c := Client{Identity: Identity{ID: "pod", Seat: "seat", Model: "m"}, URL: s.URL}
		var got *telemetry.Usage
		err := c.Run(t.Context(), turn.Request{Model: "m"}, func(e turn.Event) error {
			got = e.Usage
			return nil
		})
		if err != turn.ErrUnavailable || !sameUsage(got, &telemetry.Usage{Input: i64(10)}) {
			t.Fatalf("got usage=%+v err=%v", got, err)
		}
	})

	t.Run("cancel_on_usage_event", func(t *testing.T) {
		stopped := make(chan struct{})
		s := httptest.NewServer(Handler(id, "key", runFunc(func(ctx context.Context, req turn.Request, emit turn.Emit) error {
			defer close(stopped)
			if err := emit(turn.Event{Delta: "x"}); err != nil {
				return err
			}
			if err := emit(turn.Event{Usage: &telemetry.Usage{Input: i64(10)}}); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		})))
		defer s.Close()
		c := Client{Identity: id, URL: s.URL, Secret: "key"}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		err := c.Run(ctx, turn.Request{Model: "m"}, func(e turn.Event) error {
			if e.Usage != nil {
				cancel()
				return ctx.Err()
			}
			return nil
		})
		if err != context.Canceled {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("runner did not stop")
		}
	})
}

type reportingRunner struct {
	Runner
	status *account.Snapshot
}

func (r reportingRunner) AccountStatus() *account.Snapshot { return r.status }

func TestHeartbeatAccountBoundToRunner(t *testing.T) {
	id := Identity{ID: "pod", Provider: "codex", Seat: "s", Model: "m"}
	a := &account.Snapshot{Login: account.LoginRequired, CheckedAt: 10}
	s := httptest.NewServer(Handler(id, "worker-key", reportingRunner{status: a}))
	defer s.Close()
	c := Client{Identity: id, Secret: "worker-key", URL: s.URL}
	if got, ok := c.Probe(t.Context()); !ok || got == nil || !got.Blocked() {
		t.Fatal("account failure must preserve transport")
	}
	c.Model = "wrong"
	if got, ok := c.Probe(t.Context()); ok || got != nil {
		t.Fatal("foreign status")
	}
	c.Model = id.Model
	c.Secret = "wrong"
	if got, ok := c.Probe(t.Context()); ok || got != nil {
		t.Fatal("unauthenticated status")
	}
}

func TestInvalidSnapshotDoesNotReachGateway(t *testing.T) {
	for _, a := range []string{`{"login":"verified","checked_at":1,"plan":"sensitive"}`, `{"login":"private-email","checked_at":1}`, `{"login":"verified","checked_at":1,"primary":{"used_percent":-1}}`, `{"login":"verified","checked_at":1,"allowed":false,"limited":false}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"id":"pod","seat":"s","model":"m","account":` + a + `}`))
		}))
		c := Client{Identity: Identity{ID: "pod", Seat: "s", Model: "m"}, URL: s.URL}
		if got, ok := c.Probe(t.Context()); ok || got != nil {
			t.Fatal("untrusted account status")
		}
		s.Close()
	}
}

func TestBillingModePinnedForHealthAndTurns(t *testing.T) {
	for _, provider := range []string{"claude", "gemini"} {
		for _, mode := range []string{"", account.Subscription} {
			id := Identity{ID: "r", Provider: provider, AuthMode: mode, Seat: "s", Model: "m"}
			a := &account.Snapshot{Login: account.Verified, CheckedAt: 100, Plan: "pro"}
			s := httptest.NewServer(Handler(id, "key", reportingRunner{status: a}))
			defer s.Close()
			c := Client{Identity: id, URL: s.URL, Secret: "key"}
			if got, ok := c.Probe(t.Context()); !ok || (got != nil) != (mode == account.Subscription) {
				t.Fatal("status crossed billing mode", provider, mode, got)
			}
			if mode == "" {
				c.AuthMode = account.Subscription
			} else {
				c.AuthMode = account.APIKey
			}
			if _, ok := c.Probe(t.Context()); ok {
				t.Fatal("mode mismatch")
			}
			if err := c.Run(t.Context(), turn.Request{Model: "m"}, nil); err != turn.ErrUnavailable {
				t.Fatal("mode changed after probe", err)
			}
		}
	}
}

func TestAntigravitySubscriptionPath(t *testing.T) {
	id := Identity{ID: "r", Provider: "antigravity", Seat: "s", Model: "m"}
	if got := id.runPath(); got != "/internal/subscriptions/antigravity/run" {
		t.Fatalf("unexpected default subscription endpoint %q", got)
	}
	srv := httptest.NewServer(Handler(id, "key", reportingRunner{
		status: &account.Snapshot{Login: account.Verified, CheckedAt: 100},
		Runner: runFunc(func(context.Context, turn.Request, turn.Emit) error { return nil }),
	}))
	defer srv.Close()
	c := Client{Identity: id, URL: srv.URL, Secret: "key"}
	c.AuthMode = account.Subscription
	if got, ok := c.Probe(t.Context()); !ok || got == nil || got.Login != account.Verified {
		t.Fatal("missing subscription heartbeat")
	}
	req := turn.Request{Model: id.Model}
	if err := c.Run(t.Context(), req, nil); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"codex", "gemini", "claude"} {
		c.Provider = provider
		if c.Healthy(t.Context()) || c.Run(t.Context(), req, nil) != turn.ErrUnavailable {
			t.Fatalf("accepted %s client for Antigravity", provider)
		}
	}
	c.Provider, c.AuthMode = id.Provider, account.APIKey
	if c.runPath() != "" || c.Healthy(t.Context()) || c.Run(t.Context(), req, nil) != turn.ErrUnavailable {
		t.Fatal("unsupported billing mode fell back to a legacy endpoint")
	}
}

func TestSubscriptionGrantPinsProbeAndRun(t *testing.T) {
	id := Identity{ID: "pod", Seat: "s", Provider: "codex", Models: []string{"b", "a"}}
	srv := httptest.NewServer(Handler(id, "key", runFunc(func(_ context.Context, req turn.Request, emit turn.Emit) error {
		return emit(turn.Event{Delta: req.Model})
	})))
	defer srv.Close()
	c := Client{Identity: id, Secret: "key", URL: srv.URL}
	c.Models = []string{"a", "b"}
	if !c.Healthy(t.Context()) {
		t.Fatal("same grant in different order")
	}
	for _, model := range []string{"a", "b"} {
		var got string
		err := c.Run(t.Context(), turn.Request{Model: model}, func(e turn.Event) error { got = e.Delta; return nil })
		if err != nil || got != model {
			t.Fatal(model, got, err)
		}
	}
	if c.Run(t.Context(), turn.Request{Model: "other"}, nil) != turn.ErrInvalid {
		t.Fatal("client accepted an unregistered model")
	}
	if _, err := c.request(t.Context(), http.MethodPost, c.runPath(), strings.NewReader(`{"model":"other"}`)); err != turn.ErrInvalid {
		t.Fatal("runner accepted an unregistered model", err)
	}
	for _, models := range [][]string{{"a"}, {"a", "b", "extra"}, {"a", "c"}, {"a", "a"}, {"a", "*"}, {}} {
		c.Models = models
		if c.Healthy(t.Context()) || c.Run(t.Context(), turn.Request{Model: "a"}, nil) == nil {
			t.Fatalf("accepted different or invalid grant %v", models)
		}
	}
	c.Models, c.Model = id.Models, "a"
	if c.Healthy(t.Context()) || c.runPath() != "" {
		t.Fatal("ambiguous grant")
	}
	c.Model, c.Provider = "", "claude"
	if c.runPath() != "" {
		t.Fatal("multiple models on API key runner")
	}
	c.Identity = Identity{ID: "pod", Seat: "s", Models: []string{"a"}}
	if c.runPath() != "/internal/run" {
		t.Fatal("lost legacy endpoint")
	}
}

func TestRejectUnboundListing(t *testing.T) {
	id := Identity{ID: "r", Seat: "s", Models: []string{"m", "n"}}
	for _, field := range []string{`"listed":true`, `"model_listings":{"m":true}`, `"model_listings":{"m":false,"secret":true}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"id":"r","seat":"s","models":["n","m"],"account":{"login":"verified","checked_at":1,` + field + `}}`))
		}))
		c := Client{Identity: id, URL: s.URL}
		if c.Healthy(t.Context()) {
			t.Fatal("accepted mismatched catalog", field)
		}
		s.Close()
	}
}

func TestBoundedSubscriptionHeartbeat(t *testing.T) {
	id := Identity{ID: strings.Repeat("r", 128), Seat: strings.Repeat("s", 128), Provider: "antigravity"}
	for i := range 32 {
		id.Models = append(id.Models, fmt.Sprintf("gemini-%s%02d", strings.Repeat("m", 119), i))
	}
	a := &account.Snapshot{Login: account.Verified, CheckedAt: 1}
	a.SetListings(id.Models, map[string]bool{id.Models[31]: true})
	srv := httptest.NewServer(Handler(id, "key", reportingRunner{status: a}))
	defer srv.Close()
	c := Client{Identity: id, URL: srv.URL, Secret: "key"}
	got, ok := c.Probe(t.Context())
	if !ok || !got.CanDispatchModel(id.Provider, id.Models[31]) || got.CanDispatchModel(id.Provider, id.Models[0]) {
		t.Fatal("legal grant truncated")
	}
	id.Models = append(id.Models, "extra")
	if _, err := id.Canonical(); err == nil {
		t.Fatal("oversized grant")
	}
}

func TestModelDenialIsDistinctFromQuota(t *testing.T) {
	id := Identity{ID: "pod", Seat: "seat", Model: "sol"}
	server := httptest.NewServer(Handler(id, "key", runFunc(func(context.Context, turn.Request, turn.Emit) error { return turn.ErrModelDenied })))
	defer server.Close()
	c := Client{Identity: id, URL: server.URL, Secret: "key"}
	if err := c.Run(t.Context(), turn.Request{Model: "sol"}, nil); err != turn.ErrModelDenied {
		t.Fatal(err)
	}
}

func TestBlockedToolTerminal(t *testing.T) {
	for _, provider := range []string{"claude", "gemini", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			id := Identity{ID: "pod", Provider: provider, AuthMode: account.Subscription, Seat: "s", Model: "m"}
			srv := httptest.NewServer(Handler(id, "secret", runFunc(func(_ context.Context, _ turn.Request, emit turn.Emit) error {
				if err := emit(turn.Event{Delta: "partial"}); err != nil {
					return err
				}
				return fmt.Errorf("hidden tool name: %w", turn.ErrToolBlocked)
			})))
			defer srv.Close()
			client := Client{Identity: id, URL: srv.URL, Secret: "secret"}
			var seen string
			err := client.Run(t.Context(), turn.Request{Model: "m"}, func(event turn.Event) error { seen += event.Delta; return nil })
			if seen != "partial" || err != turn.ErrToolBlocked || turn.AffectsAdmission(err) {
				t.Fatalf("unexpected terminal %q %v", seen, err)
			}
		})
	}
}

func TestClaudeSDKGrant(t *testing.T) {
	id := Identity{ClaudeSDK: true, ID: "pod", Provider: "claude", Seat: "a", AuthMode: account.Subscription, Model: "model"}
	srv := httptest.NewServer(Handler(id, "key", runFunc(func(context.Context, turn.Request, turn.Emit) error { return nil })))
	defer srv.Close()
	c := Client{Identity: id, URL: srv.URL, Secret: "key"}
	if !c.Healthy(t.Context()) {
		t.Fatal("matching identity rejected")
	}
	c.ClaudeSDK = false
	if c.Healthy(t.Context()) || c.runPath() == id.runPath() || c.Run(t.Context(), turn.Request{Model: "model"}, nil) == nil {
		t.Fatal("mismatched feature grant accepted")
	}
	for _, v := range []Identity{{Provider: "gemini", AuthMode: account.Subscription}, {Provider: "claude", AuthMode: account.APIKey}} {
		v.Model, v.ClaudeSDK = "m", true
		if _, err := v.Canonical(); err == nil {
			t.Fatal("invalid SDK provider")
		}
	}
}

func TestAntigravityMCPIsPinned(t *testing.T) {
	id := Identity{Provider: "antigravity", Model: "gemini-test"}
	legacy := id.runPath()
	id.AntigravityMCP = true
	if p := id.runPath(); p == "" || p == legacy {
		t.Fatal("MCP must pin even a single model")
	}
	id.Provider = "codex"
	if _, err := id.Canonical(); err == nil {
		t.Fatal("accepted another provider")
	}
}
