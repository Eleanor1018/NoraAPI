package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestForwardNativePathsAuthAndStream(t *testing.T) {
	const secret = "sk-native-secret-123"
	maxModel := "a" + strings.Repeat("0", 127)
	cases := []struct {
		name, suffix, proto, model, reqBody, respCT, c1, c2, wantPath, wantQuery, wantAuth, wantVer string
		stream                                                                                      bool
	}{
		{"anthropic_json", "/v1", "anthropic", "", `{"model":"claude-sonnet-4-5","max_tokens":64,"stream":false}`, "application/json; charset=utf-8", "  {\"id\":\"msg_1\"}\n", "", "/v1/messages", "", "x-api-key", "2023-06-01", false},
		{"anthropic_sse", "/v1/", "anthropic", "claude-sonnet-4-5", `{"model":"claude-sonnet-4-5","stream":true}`, "text/event-stream", "event: message_start\ndata: {\"type\":\"message_start\"}\n\n", "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", "/v1/messages", "", "x-api-key", "2023-06-01", true},
		{"gemini_json", "/v1beta", "gemini", "gemini-2.5-flash_001", `{"contents":[{"parts":[{"text":"hi"}]}]}`, "application/json; charset=UTF-8", `{"candidates":[{"finishReason":"STOP"}]}`, "", "/v1beta/models/gemini-2.5-flash_001:generateContent", "", "x-goog-api-key", "", false},
		{"gemini_sse", "/v1beta/", "gemini", "gemini-2.5-pro", `{"contents":[{"parts":[{"text":"hi"}]}]}`, "text/event-stream; charset=UTF-8", "data: {\"candidates\":[{\"index\":0}]}\n\n", "data: {\"candidates\":[{\"finishReason\":\"STOP\"}]}\n\n", "/v1beta/models/gemini-2.5-pro:streamGenerateContent", "alt=sse", "x-goog-api-key", "", true},
		{"gemini_max_model", "/v1beta", "gemini", maxModel, `{"contents":[]}`, "application/json", `{"candidates":[]}`, "", "/v1beta/models/" + maxModel + ":generateContent", "", "x-goog-api-key", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotReq, gotBody, flushed := make(chan *http.Request, 1), make(chan string, 1), make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				gotReq <- r.Clone(context.Background())
				gotBody <- string(b)
				w.Header().Set("Content-Type", tc.respCT)
				w.Header().Set("X-Upstream-Secret", "no-leak")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tc.c1)
				if tc.c2 != "" {
					w.(http.Flusher).Flush()
					select {
					case <-flushed:
					case <-r.Context().Done():
						return
					}
					_, _ = io.WriteString(w, tc.c2)
				}
			}))
			defer srv.Close()
			defer close(flushed)
			c, _ := New(srv.URL+tc.suffix, secret)
			spy := newSpyResponseWriter()
			spy.onFlush = func(n int, _ []byte) {
				if tc.stream && n == 1 {
					flushed <- struct{}{}
				}
			}
			if err := c.ForwardNative(t.Context(), spy, tc.proto, tc.model, tc.stream, []byte(tc.reqBody)); err != nil {
				t.Fatalf("ForwardNative: %v", err)
			}
			req, reqBody := <-gotReq, <-gotBody
			if req.Method != http.MethodPost || req.URL.Path != tc.wantPath || req.URL.RawQuery != tc.wantQuery || reqBody != tc.reqBody ||
				req.Header.Get("Authorization") != "" || strings.Contains(req.URL.RawQuery, secret) || req.Header.Get(tc.wantAuth) != secret || req.Header.Get("anthropic-version") != tc.wantVer {
				t.Fatalf("req=%s %s?%s hdr=%v body=%q", req.Method, req.URL.Path, req.URL.RawQuery, req.Header, reqBody)
			}
			allowed := map[string]bool{http.CanonicalHeaderKey(tc.wantAuth): true, "Content-Type": true, "Accept": true, "Content-Length": true, "User-Agent": true, "Accept-Encoding": true}
			for k := range req.Header {
				if !allowed[k] && (tc.wantVer == "" || k != "Anthropic-Version") {
					t.Errorf("unexpected header %q", k)
				}
			}
			st, _, flushes, hdr, body := spy.snapshot()
			if st != http.StatusOK || hdr.Get("X-Upstream-Secret") != "" || string(body) != tc.c1+tc.c2 ||
				(tc.stream && (hdr.Get("Content-Type") != "text/event-stream" || hdr.Get("Cache-Control") != "no-cache" || hdr.Get("X-Accel-Buffering") != "no" || flushes < 2)) ||
				(!tc.stream && hdr.Get("Content-Type") != "application/json") {
				t.Fatalf("status=%d flushes=%d hdr=%v body=%q", st, flushes, hdr, string(body))
			}
		})
	}
}

func TestForwardNativeValidation(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	c, _ := New(srv.URL+"/v1beta", "sk-test")
	for i, tc := range [][2]string{
		{"", "gemini-2.5-flash"}, {"responses", "m"}, {"chat_completions", "m"}, {"Anthropic", ""}, {"Gemini", "gemini-2.5-flash"}, {"messages", ""},
		{"gemini", ""}, {"gemini", "."}, {"gemini", ".."}, {"gemini", "../other"}, {"gemini", "a/../b"}, {"gemini", "a..b"}, {"gemini", "models/gemini"},
		{"gemini", `a\b`}, {"gemini", "-gemini"}, {"gemini", ".gemini"}, {"gemini", "_gemini"}, {"gemini", "gemini?key=x"}, {"gemini", "gemini#frag"},
		{"gemini", "gemini:countTokens"}, {"gemini", "gemini%2f.."}, {"gemini", "gemini 2.5"}, {"gemini", "gemini\r\n"}, {"gemini", "a" + strings.Repeat("b", 128)},
	} {
		spy := newSpyResponseWriter()
		if err := c.ForwardNative(t.Context(), spy, tc[0], tc[1], i%2 == 1, []byte(`{}`)); !errors.Is(err, turn.ErrInvalid) {
			t.Errorf("(%q,%q): err=%v, want ErrInvalid", tc[0], tc[1], err)
		}
		spy.assertUntouched(t)
	}
	var nilCtx context.Context
	spy := newSpyResponseWriter()
	if hits.Load() != 0 || !errors.Is((*Client)(nil).ForwardNative(t.Context(), spy, "anthropic", "", false, nil), turn.ErrUnavailable) || !errors.Is(c.ForwardNative(t.Context(), nil, "gemini", "gemini-2.5-flash", false, nil), turn.ErrUnavailable) || !errors.Is(c.ForwardNative(nilCtx, spy, "anthropic", "", false, nil), turn.ErrInvalid) {
		t.Fatalf("guard check failed (hits=%d)", hits.Load())
	}
	spy.assertUntouched(t)
}

func TestForwardNativeFailures(t *testing.T) {
	const secret = "sk-fail-secret"
	cases := []struct {
		name, proto, model, body, hKey, hVal string
		status                               int
		timeout, wantRetry                   time.Duration
		wantErr                              error
	}{
		{"anthropic_400", "anthropic", "", "UPSTREAM_DETAIL", "Content-Type", "application/json", 400, 2 * time.Second, 0, turn.ErrInvalid},
		{"gemini_422", "gemini", "gemini-2.5-flash", "", "", "", 422, 2 * time.Second, 0, turn.ErrInvalid},
		{"anthropic_429", "anthropic", "", "", "Retry-After", "7", 429, 2 * time.Second, 7 * time.Second, turn.ErrBusy},
		{"gemini_401", "gemini", "gemini-2.5-flash", "UPSTREAM_DETAIL", "", "", 401, 2 * time.Second, 0, turn.ErrUnavailable},
		{"gemini_redirect", "gemini", "gemini-2.5-flash", "", "Location", "/elsewhere", 302, 2 * time.Second, 0, turn.ErrUnavailable},
		{"anthropic_bad_json", "anthropic", "", `{"id":`, "Content-Type", "application/json", 200, 2 * time.Second, 0, turn.ErrUnavailable},
		{"gemini_timeout", "gemini", "gemini-2.5-flash", "", "", "", 0, 40 * time.Millisecond, 0, context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			done := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.status == 0 {
					select {
					case <-r.Context().Done():
					case <-done:
					}
					return
				}
				if tc.hKey != "" {
					w.Header().Set(tc.hKey, tc.hVal)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			defer close(done)
			c, _ := New(srv.URL+"/v1", secret)
			ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
			defer cancel()
			spy := newSpyResponseWriter()
			err := c.ForwardNative(ctx, spy, tc.proto, tc.model, false, []byte(`{}`))
			var rl *turn.RateLimit
			if !errors.Is(err, tc.wantErr) || hits.Load() != 1 || (tc.wantRetry > 0 && (!errors.As(err, &rl) || rl.After != tc.wantRetry)) || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "UPSTREAM_DETAIL") {
				t.Fatalf("err=%v want=%v hits=%d", err, tc.wantErr, hits.Load())
			}
			spy.assertUntouched(t)
		})
	}
}
