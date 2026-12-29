// Package tunnel carries the existing private Runner protocol over an
// outbound WebSocket. HTTP/2 multiplexes probes, cancellation and execution
// on a single connection without exposing a general-purpose TCP proxy.
package tunnel

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/net/http2"
)

// Link binds exactly one preauthorized Runner to a reverse transport.
type Link struct {
	lock sync.Mutex
	conn atomic.Pointer[connection]
}

// Publish the negotiated capability with its connection, never across reconnects.
type connection struct {
	*http2.ClientConn
	gzipTurns bool
}

func (l *Link) RoundTrip(r *http.Request) (*http.Response, error) {
	cc := l.conn.Load()
	if cc == nil {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, errors.New("runner disconnected")
	}
	if cc.gzipTurns {
		var err error
		r, err = encodeTurn(r)
		if err != nil {
			return nil, err
		}
	}
	return cc.RoundTrip(r)
}

// HTTP/2 closes its transport when the peer disappears. Wake Accept
// immediately so the dead link cannot block the Runner's first retry.
// Cancelling a single stream never closes this shared connection.
type linkConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (c *linkConn) Close() error {
	c.cancel()
	return c.Conn.Close()
}

// Accept must only be called after authentication. Never replace a live
// connection or publish one to the scheduler until its identity matches.
func (l *Link) Accept(w http.ResponseWriter, r *http.Request, probe func(context.Context, http.RoundTripper) bool, observe func(bool)) {
	if !l.lock.TryLock() {
		w.WriteHeader(http.StatusConflict)
		return
	}
	defer l.lock.Unlock()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{gzipProtocol}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	transport, err := http2.ConfigureTransports(&http.Transport{})
	if err != nil {
		return
	}
	transport.ReadIdleTimeout = 20 * time.Second
	transport.PingTimeout = 10 * time.Second
	transport.WriteByteTimeout = 10 * time.Second
	cc, err := transport.NewClientConn(&linkConn{Conn: conn, cancel: cancel})
	if err != nil {
		return
	}
	defer cc.Close()
	// Validate on the private connection before making the transport visible.
	if !probe(ctx, cc) {
		return
	}
	l.conn.Store(&connection{ClientConn: cc, gzipTurns: ws.Subprotocol() == gzipProtocol})
	observe(true)
	defer func() {
		l.conn.Store(nil)
		observe(false)
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if cc.State().Closed {
			return
		}
		// Stop admission immediately, but preserve active streams across
		// a transient missed probe. Dead peers are also detected by HTTP/2.
		if probe(ctx, cc) {
			failures = 0
			observe(true)
		} else {
			failures++
			observe(false)
			if failures >= 3 {
				return
			}
		}
	}
}

// Connect reestablishes a single outbound channel with bounded backoff.
// Only literal loopback addresses may be used without TLS.
func Connect(ctx context.Context, origin, id, secret string, handler http.Handler) error {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(origin, "?#") || strings.Trim(u.Path, "/") != "" || id == "" || secret == "" {
		return errors.New("invalid gateway origin or runner identity")
	}
	switch {
	case u.Scheme == "https":
		u.Scheme = "wss"
	case u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback():
		u.Scheme = "ws"
	default:
		return errors.New("reverse runner requires HTTPS except on loopback")
	}
	endpoint := u.JoinPath("internal", "runners", url.PathEscape(id), "connect").String()
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		serve(ctx, endpoint, secret, handler)
		if time.Since(start) > 30*time.Second {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
			delay = min(delay*2, 30*time.Second)
		}
	}
	return nil
}

func serve(ctx context.Context, endpoint, secret string, handler http.Handler) {
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dial, endpoint, &websocket.DialOptions{
		Subprotocols: []string{gzipProtocol},
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + secret}},
		HTTPClient: &http.Client{
			Transport:     &http.Transport{},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	srv := http2.Server{MaxConcurrentStreams: 4, ReadIdleTimeout: 20 * time.Second, PingTimeout: 10 * time.Second}
	// ServeConn can return before its handlers. Drain the previous generation
	// before reconnecting so a new connection cannot race CLI teardown.
	generation, stop := context.WithCancel(ctx)
	handler = decodeTurns(handler, secret, ws.Subprotocol() == gzipProtocol)
	var active sync.RWMutex
	guarded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.RLock()
		defer active.RUnlock()
		if generation.Err() == nil {
			handler.ServeHTTP(w, r)
		}
	})
	srv.ServeConn(conn, &http2.ServeConnOpts{Context: generation, Handler: guarded})
	stop()
	active.Lock()
	active.Unlock()
}
