package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestForwardNativePathsAuthAndStream(t *testing.T) {
	const secret = "sk-native-secret-123"
	maxModel := "a" + strings.Repeat("0", 127)
	cases := []struct {
		name, suffix, proto, model, reqBody, respCT string
		stream                                      bool
		chunks                                      []string
		wantPath, wantQuery, wantAuth, wantVer      string
	}{
		{"anthropic_json", "/v1", "anthropic", "", `{"model":"claude-sonnet-4-5","max_tokens":64,"stream":false}`, "application/json; charset=utf-8", false, []string{"  {\"id\":\"msg_1\"}\n"}, "/v1/messages", "", "x-api-key", "2023-06-01"},
		{"anthropic_sse", "/v1/", "anthropic", "claude-sonnet-4-5", `{"model":"claude-sonnet-4-5","stream":true}`, "text/event-stream", true, []string{"event: message_start\ndata: {\"type\":\"message_start\"}\n\n", "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"}, "/v1/messages", "", "x-api-key", "2023-06-01"},
		{"gemini_json", "/v1beta", "gemini", "gemini-2.5-flash_001", `{"contents":[{"parts":[{"text":"hi"}]}]}`, "application/json; charset=UTF-8", false, []string{`{"candidates":[{"finishReason":"STOP"}]}`}, "/v1beta/models/gemini-2.5-flash_001:generateContent", "", "x-goog-api-key", ""},
		{"gemini_sse", "/v1beta/", "gemini", "gemini-2.5-pro", `{"contents":[{"parts":[{"text":"hi"}]}]}`, "text/event-stream; charset=UTF-8", true, []string{"data: {\"candidates\":[{\"index\":0}]}\n\n", "data: {\"candidates\":[{\"finishReason\":\"STOP\"}]}\n\n"}, "/v1beta/models/gemini-2.5-pro:streamGenerateContent", "alt=sse", "x-goog-api-key", ""},
		{"gemini_max_model", "/v1beta", "gemini", maxModel, `{"contents":[]}`, "application/json", false, []string{`{"candidates":[]}`}, "/v1beta/models/" + maxModel + ":generateContent", "", "x-goog-api-key", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			type reqCap struct {
				method, path, query, body string
				hdr                       http.Header
			}
			gotCh := make(chan reqCap, 1)
			var once sync.Once
			flushed := make(chan struct{})
			unlock := func() { once.Do(func() { close(flushed) }) }
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				gotCh <- reqCap{r.Method, r.URL.Path, r.URL.RawQuery, string(b), r.Header.Clone()}
				w.Header().Set("Content-Type", tc.respCT)
				w.Header().Set("X-Upstream-Secret", "no-leak")
				w.WriteHeader(http.StatusOK)
				fl, _ := w.(http.Flusher)
				for i, chunk := range tc.chunks {
					_, _ = io.WriteString(w, chunk)
					if len(tc.chunks) > 1 && fl != nil {
						fl.Flush()
					}
					if i == 0 && len(tc.chunks) > 1 {
						select {
						case <-flushed:
						case <-r.Context().Done():
							return
						}
					}
				}
			}))
			defer srv.Close()
			defer unlock()
			c, err := New(srv.URL+tc.suffix, secret)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			spy := newSpyResponseWriter()
			if len(tc.chunks) > 1 {
				spy.onFlush = func(n int, _ []byte) {
					if n == 1 {
						unlock()
					}
				}
			}
			if err := c.ForwardNative(t.Context(), spy, tc.proto, tc.model, tc.stream, []byte(tc.reqBody)); err != nil {
				t.Fatalf("ForwardNative: %v", err)
			}
			got := <-gotCh
			if got.method != http.MethodPost || got.path != tc.wantPath || got.query != tc.wantQuery || got.body != tc.reqBody {
				t.Fatalf("req=%s %s?%s %q, want POST %s?%s %q", got.method, got.path, got.query, got.body, tc.wantPath, tc.wantQuery, tc.reqBody)
			}
			if got.hdr.Get("Authorization") != "" || strings.Contains(got.query, secret) || got.hdr.Get(tc.wantAuth) != secret || got.hdr.Get("anthropic-version") != tc.wantVer {
				t.Fatalf("bad auth hdr=%v query=%q", got.hdr, got.query)
			}
			allowed := map[string]bool{http.CanonicalHeaderKey(tc.wantAuth): true, "Content-Type": true, "Accept": true, "Content-Length": true, "User-Agent": true, "Accept-Encoding": true}
			if tc.wantVer != "" {
				allowed["Anthropic-Version"] = true
			}
			for k := range got.hdr {
				if !allowed[k] {
					t.Errorf("unexpected header %q", k)
				}
			}
			st, _, flushes, hdr, body := spy.snapshot()
			if st != http.StatusOK || hdr.Get("X-Upstream-Secret") != "" || string(body) != strings.Join(tc.chunks, "") {
				t.Fatalf("status=%d leak=%q body=%q", st, hdr.Get("X-Upstream-Secret"), string(body))
			}
			if tc.stream && (hdr.Get("Content-Type") != "text/event-stream" || hdr.Get("Cache-Control") != "no-cache" || hdr.Get("X-Accel-Buffering") != "no" || flushes < len(tc.chunks)) {
				t.Fatalf("sse hdr=%v flushes=%d", hdr, flushes)
			}
			if !tc.stream && hdr.Get("Content-Type") != "application/json" {
				t.Fatalf("json Content-Type=%q", hdr.Get("Content-Type"))
			}
		})
	}
}

func TestForwardNativeValidation(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	c, err := New(srv.URL+"/v1beta", "sk-test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	bad := []struct {
		proto, model string
		stream       bool
	}{
		{"", "gemini-2.5-flash", false}, {"responses", "m", false}, {"chat_completions", "m", false},
		{"Anthropic", "", false}, {"Gemini", "gemini-2.5-flash", false}, {"messages", "", false},
		{"gemini", "", false}, {"gemini", ".", false}, {"gemini", "..", true}, {"gemini", "../other", false},
		{"gemini", "a/../b", false}, {"gemini", "a..b", false}, {"gemini", "models/gemini", false},
		{"gemini", `a\b`, false}, {"gemini", "-gemini", false}, {"gemini", ".gemini", false},
		{"gemini", "_gemini", false}, {"gemini", "gemini?key=x", false}, {"gemini", "gemini#frag", false},
		{"gemini", "gemini:countTokens", false}, {"gemini", "gemini%2f..", true},
		{"gemini", "gemini 2.5", false}, {"gemini", "gemini\r\n", false}, {"gemini", "a" + strings.Repeat("b", 128), false},
	}
	for _, tc := range bad {
		spy := newSpyResponseWriter()
		if err := c.ForwardNative(t.Context(), spy, tc.proto, tc.model, tc.stream, []byte(`{}`)); !errors.Is(err, turn.ErrInvalid) {
			t.Errorf("(%q,%q,%v): err=%v, want ErrInvalid", tc.proto, tc.model, tc.stream, err)
		}
		spy.assertUntouched(t)
	}
	var nilCtx context.Context
	spy := newSpyResponseWriter()
	if hits.Load() != 0 || !errors.Is((*Client)(nil).ForwardNative(t.Context(), spy, "anthropic", "", false, nil), turn.ErrUnavailable) ||
		!errors.Is(c.ForwardNative(t.Context(), nil, "gemini", "gemini-2.5-flash", false, nil), turn.ErrUnavailable) ||
		!errors.Is(c.ForwardNative(nilCtx, spy, "anthropic", "", false, nil), turn.ErrInvalid) {
		t.Fatalf("guard check failed (hits=%d)", hits.Load())
	}
	spy.assertUntouched(t)
}

func TestForwardNativeFailures(t *testing.T) {
	const secret = "sk-fail-secret"
	cases := []struct {
		name, proto, model, ct, body, retry, loc string
		status                                   int
		block                                    bool
		wantErr                                  error
		wantRetry                                time.Duration
	}{
		{"anthropic_400", "anthropic", "", "application/json", "UPSTREAM_DETAIL", "", "", 400, false, turn.ErrInvalid, 0},
		{"gemini_422", "gemini", "gemini-2.5-flash", "application/json", "", "", "", 422, false, turn.ErrInvalid, 0},
		{"anthropic_429", "anthropic", "", "application/json", "", "7", "", 429, false, turn.ErrBusy, 7 * time.Second},
		{"gemini_401", "gemini", "gemini-2.5-flash", "application/json", "UPSTREAM_DETAIL", "", "", 401, false, turn.ErrUnavailable, 0},
		{"gemini_redirect", "gemini", "gemini-2.5-flash", "", "", "", "/elsewhere", 302, false, turn.ErrUnavailable, 0},
		{"anthropic_bad_json", "anthropic", "", "application/json", `{"id":`, "", "", 200, false, turn.ErrUnavailable, 0},
		{"gemini_timeout", "gemini", "gemini-2.5-flash", "", "", "", "", 0, true, context.DeadlineExceeded, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			done := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.block {
					select {
					case <-r.Context().Done():
					case <-done:
					}
					return
				}
				if tc.ct != "" {
					w.Header().Set("Content-Type", tc.ct)
				}
				if tc.retry != "" {
					w.Header().Set("Retry-After", tc.retry)
				}
				if tc.loc != "" {
					w.Header().Set("Location", tc.loc)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			defer close(done)
			c, err := New(srv.URL+"/v1", secret)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			ctx := t.Context()
			if tc.block {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 40*time.Millisecond)
				defer cancel()
			}
			spy := newSpyResponseWriter()
			err = c.ForwardNative(ctx, spy, tc.proto, tc.model, false, []byte(`{}`))
			if !errors.Is(err, tc.wantErr) || hits.Load() != 1 {
				t.Fatalf("err=%v want=%v hits=%d", err, tc.wantErr, hits.Load())
			}
			var rl *turn.RateLimit
			if tc.wantRetry > 0 && (!errors.As(err, &rl) || rl.After != tc.wantRetry) {
				t.Fatalf("rate limit=%v want=%v", err, tc.wantRetry)
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "UPSTREAM_DETAIL") {
				t.Fatalf("leaked detail: %v", err)
			}
			spy.assertUntouched(t)
		})
	}
}
