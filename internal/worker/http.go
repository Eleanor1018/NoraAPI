// Package worker transports a single turn to a specific runner. A stream
// without a terminal frame is always a failure, even after visible output.
package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type heartbeat struct {
	Identity
	Account *account.Snapshot `json:"account,omitempty"`
}

type Runner interface {
	Run(context.Context, turn.Request, turn.Emit) error
}

type frame struct {
	Event *turn.Event `json:"event,omitempty"`
	End   string      `json:"end,omitempty"`
	// An incompatible diagnostic must never fail an otherwise valid turn.
	RunnerPath json.RawMessage `json:"runner_path,omitempty"`
	EmptyCause json.RawMessage `json:"empty_cause,omitempty"`
}

// Empty completions cannot also have a first-content timing.
func (f frame) emptyCause() string {
	if len(f.RunnerPath) != 0 || len(f.EmptyCause) == 0 || len(f.EmptyCause) > 64 {
		return ""
	}
	var cause string
	if json.Unmarshal(f.EmptyCause, &cause) != nil || !telemetry.ValidEmptyCause(cause) {
		return ""
	}
	return cause
}

func terminal(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, turn.ErrModelDenied):
		return "model_denied"
	case errors.Is(err, turn.ErrQuota):
		return "quota"
	case errors.Is(err, turn.ErrToolBlocked):
		return "tool_blocked"
	case errors.Is(err, turn.ErrInvalid):
		return "invalid"
	case errors.Is(err, turn.ErrBusy):
		return "busy"
	default:
		return "unavailable"
	}
}

func Handler(identity Identity, secret string, runner Runner) http.Handler {
	identity, err := identity.Canonical()
	if err != nil {
		return http.NotFoundHandler()
	}
	key := auth.Key(secret)
	active := make(chan struct{}, 1)
	var waiting atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		h := heartbeat{Identity: identity}
		if source, ok := runner.(interface{ AccountStatus() *account.Snapshot }); ok && account.Mode(identity.Provider, identity.AuthMode) == account.Subscription {
			h.Account = source.AccountStatus()
			if h.Account != nil && !h.Account.ValidFor(identity.ModelIDs()) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(h)
	})
	mux.HandleFunc("POST "+identity.runPath(), func(w http.ResponseWriter, r *http.Request) {
		// A stream reset can free the gateway lease just before the old CLI
		// finishes teardown. Allow one successor to wait without replaying it.
		select {
		case active <- struct{}{}:
		default:
			if !waiting.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			select {
			case active <- struct{}{}:
				waiting.Store(false)
			case <-timer.C:
				waiting.Store(false)
				w.WriteHeader(http.StatusTooManyRequests)
				return
			case <-r.Context().Done():
				waiting.Store(false)
				return
			}
		}
		defer func() { <-active }()
		if r.Context().Err() != nil {
			return
		}
		var req turn.Request
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req) != nil || !slices.Contains(identity.ModelIDs(), req.Model) {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		enc := json.NewEncoder(w)
		rc := http.NewResponseController(w)
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		var path *telemetry.RunnerPath
		if identity.Provider == "codex" {
			path = new(telemetry.RunnerPath)
			ctx = turn.WithPath(ctx, path)
		}
		sawContent := false
		writeFrame := func(e turn.Event) error {
			if err := enc.Encode(frame{Event: &e}); err != nil {
				cancel()
				return err
			}
			if err := rc.Flush(); err != nil {
				cancel()
				return err
			}
			return nil
		}
		// Use the same post-decode boundary for compressed and plain turns.
		started := time.Now()
		err := withHeartbeat(ctx, 15*time.Second, func(emit turn.Emit) error {
			return runner.Run(ctx, req, emit)
		}, func(e turn.Event) error {
			if path != nil && !sawContent && (e.Delta != "" || e.Call != nil) {
				path.FirstMS = time.Since(started).Milliseconds()
				sawContent = true
			}
			return forwardEvent(e, writeFrame)
		})
		last := frame{End: terminal(err)}
		if sawContent && path.Valid() {
			last.RunnerPath, _ = json.Marshal(path)
		} else if !sawContent && err == nil && ctx.Err() == nil && path != nil && telemetry.ValidEmptyCause(path.EmptyCause) {
			last.EmptyCause, _ = json.Marshal(path.EmptyCause)
		}
		_ = enc.Encode(last)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret == "" || auth.From(r) != key {
			w.WriteHeader(401)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

type Client struct {
	Identity
	URL       string
	Secret    string
	Transport http.RoundTripper
}

// No redirects, environment proxy, or automatic application-level retry.
var client = &http.Client{
	Transport:     &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c Client) request(ctx context.Context, method, path string, body io.Reader) (io.ReadCloser, error) {
	r, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.URL, "/")+path, body)
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	r.Header.Set("Authorization", "Bearer "+c.Secret)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	var resp *http.Response
	if c.Transport != nil {
		resp, err = c.Transport.RoundTrip(r)
	} else {
		resp, err = client.Do(r)
	}
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	if resp.StatusCode == 200 {
		return resp.Body, nil
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case 400:
		return nil, turn.ErrInvalid
	case 429:
		return nil, turn.ErrBusy
	default:
		return nil, turn.ErrUnavailable
	}
}

func (c Client) Healthy(ctx context.Context) bool {
	_, ok := c.Probe(ctx)
	return ok
}

// Probe reports authenticated connectivity independently of account readiness.
func (c Client) Probe(ctx context.Context) (*account.Snapshot, bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	body, err := c.request(ctx, http.MethodGet, "/internal/health", nil)
	if err != nil {
		return nil, false
	}
	defer body.Close()
	var h heartbeat
	raw, err := io.ReadAll(io.LimitReader(body, (16<<10)+1))
	if err != nil || len(raw) > 16<<10 || json.Unmarshal(raw, &h) != nil {
		return nil, false
	}
	got, err := h.Identity.Canonical()
	want, expectedErr := c.Identity.Canonical()
	if err != nil || expectedErr != nil || got.ID != want.ID || got.Seat != want.Seat ||
		got.AntigravityMCP != want.AntigravityMCP || got.ClaudeSDK != want.ClaudeSDK || got.Provider != want.Provider || got.AuthMode != want.AuthMode || !slices.Equal(got.ModelIDs(), want.ModelIDs()) ||
		(h.Account != nil && (want.AuthMode != account.Subscription || !h.Account.ValidFor(want.ModelIDs()))) {
		return nil, false
	}
	return h.Account, true
}

func (c Client) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	path := c.runPath()
	if path == "" {
		return turn.ErrUnavailable
	}
	if !slices.Contains(c.ModelIDs(), req.Model) {
		return turn.ErrInvalid
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(req); err != nil {
		return turn.ErrInvalid
	}
	body, err := c.request(ctx, http.MethodPost, path, &b)
	if err != nil {
		return err
	}
	defer body.Close()
	dec := json.NewDecoder(io.LimitReader(body, 64<<20))
	sawContent := false
	for {
		var f frame
		if dec.Decode(&f) != nil {
			return turn.ErrUnavailable
		}
		if f.Event != nil {
			if f.Event.Delta != "" || f.Event.Call != nil {
				sawContent = true
			}
			if err := forwardEvent(*f.Event, emit); err != nil {
				return err
			}
			continue
		}
		var result error
		switch f.End {
		case "ok":
		case "model_denied":
			result = turn.ErrModelDenied
		case "quota":
			result = turn.ErrQuota
		case "tool_blocked":
			result = turn.ErrToolBlocked
		case "invalid":
			result = turn.ErrInvalid
		case "busy":
			result = turn.ErrBusy
		case "unavailable":
			result = turn.ErrUnavailable
		default:
			return turn.ErrUnavailable
		}
		if dst := turn.Path(ctx); dst != nil && (c.Provider == "codex" || c.Provider == "") {
			if sawContent {
				if path := telemetry.DecodeRunnerPath(f.RunnerPath); path != nil {
					*dst = *path
				}
			} else if result == nil && ctx.Err() == nil {
				dst.EmptyCause = f.emptyCause()
			}
		}
		return result
	}
}

// Only admitted turns send keepalives. The scheduler can still return a
// normal 429 or 503 until a worker accepts the request.
func withHeartbeat(ctx context.Context, interval time.Duration, run func(turn.Emit) error, emit turn.Emit) error {
	var mu sync.Mutex
	send := func(e turn.Event) error {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return emit(e)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				if send(turn.Event{KeepAlive: true}) != nil {
					return
				}
			}
		}
	}()
	defer func() { close(stop); <-done }()
	return run(send)
}

func forwardEvent(ev turn.Event, emit turn.Emit) error {
	if emit == nil {
		return nil
	}
	usage := telemetry.NormalizeUsage(ev.Usage, false)
	ev.Usage = nil
	if usage != nil {
		if err := emit(turn.Event{Usage: usage}); err != nil {
			return err
		}
	}
	if ev.KeepAlive || ev.Delta != "" || ev.Call != nil {
		return emit(ev)
	}
	return nil
}

// CheckModel exercises the real transport, without accepting an administrator
// supplied prompt, retaining the reply or granting any tools or session scope.
func (c Client) CheckModel(ctx context.Context, model string) error {
	req := turn.Request{Model: model, Input: []json.RawMessage{turn.TextMessage("user", "Reply only with OK.")}}
	text := false
	err := c.Run(ctx, req, func(e turn.Event) error {
		if e.Call != nil {
			return turn.ErrUnavailable
		}
		text = text || strings.TrimSpace(e.Delta) != ""
		return nil
	})
	if err != nil {
		return err
	}
	if !text {
		return turn.ErrUnavailable
	}
	return ctx.Err()
}
