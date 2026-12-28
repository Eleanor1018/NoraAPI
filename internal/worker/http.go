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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type Identity struct {
	AuthMode string `json:"auth_mode,omitempty"`
	Provider string `json:"provider,omitempty"`
	ID       string `json:"id"`
	Seat     string `json:"seat"`
	Model    string `json:"model"`
}

func (id Identity) normalized() Identity {
	// Pre-v0.5 runners could only run Codex.
	if id.Provider == "" {
		id.Provider = "codex"
	}
	id.AuthMode = account.Mode(id.Provider, id.AuthMode)
	return id
}

// Legacy runners used Codex login or provider API keys. A distinct
// subscription endpoint prevents an old or recently replaced HTTP runner
// from silently accepting a turn under the wrong billing method.
func (id Identity) runPath() string {
	id = id.normalized()
	if id.AuthMode == "" {
		return ""
	}
	if id.AuthMode == account.Subscription && id.Provider != "codex" {
		return "/internal/subscriptions/" + id.Provider + "/run"
	}
	return "/internal/run"
}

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
}

func terminal(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, turn.ErrQuota):
		return "quota"
	case errors.Is(err, turn.ErrInvalid):
		return "invalid"
	case errors.Is(err, turn.ErrBusy):
		return "busy"
	default:
		return "unavailable"
	}
}

func Handler(identity Identity, secret string, runner Runner) http.Handler {
	path := identity.runPath()
	if path == "" {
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
		}
		_ = json.NewEncoder(w).Encode(h)
	})
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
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
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req) != nil || req.Model != identity.Model {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		enc := json.NewEncoder(w)
		rc := http.NewResponseController(w)
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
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
		err := withHeartbeat(ctx, 15*time.Second, func(emit turn.Emit) error {
			return runner.Run(ctx, req, emit)
		}, func(e turn.Event) error {
			return forwardEvent(e, writeFrame)
		})
		_ = enc.Encode(frame{End: terminal(err)})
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
	raw, err := io.ReadAll(io.LimitReader(body, 4097))
	if err != nil || len(raw) > 4096 || json.Unmarshal(raw, &h) != nil {
		return nil, false
	}
	h.Identity = h.Identity.normalized()
	c.Identity = c.Identity.normalized()
	if c.AuthMode == "" || h.Identity != c.Identity || (h.Account != nil && (c.AuthMode != account.Subscription || !h.Account.Valid())) {
		return nil, false
	}
	return h.Account, true
}

func (c Client) Run(ctx context.Context, req turn.Request, emit turn.Emit) error {
	path := c.runPath()
	if path == "" {
		return turn.ErrUnavailable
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
	for {
		var f frame
		if dec.Decode(&f) != nil {
			return turn.ErrUnavailable
		}
		if f.Event != nil {
			if err := forwardEvent(*f.Event, emit); err != nil {
				return err
			}
			continue
		}
		switch f.End {
		case "ok":
			return nil
		case "quota":
			return turn.ErrQuota
		case "invalid":
			return turn.ErrInvalid
		case "busy":
			return turn.ErrBusy
		default:
			return turn.ErrUnavailable
		}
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
