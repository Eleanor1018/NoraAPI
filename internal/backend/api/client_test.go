package api

import (
	"bytes"
	"compress/gzip"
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

type spyResponseWriter struct {
	mu           sync.Mutex
	header       http.Header
	headerCalled bool
	wroteHeader  bool
	status       int
	body         bytes.Buffer
	flushes      int
	onWrite      func(writeNum int, p []byte) error
	onFlush      func(flushes int, data []byte)
	writes       int
}

func newSpyResponseWriter() *spyResponseWriter {
	return &spyResponseWriter{header: make(http.Header)}
}

func (s *spyResponseWriter) Header() http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.headerCalled = true
	return s.header
}

func (s *spyResponseWriter) WriteHeader(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.wroteHeader {
		s.wroteHeader = true
		s.status = code
	}
}

func (s *spyResponseWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	if !s.wroteHeader {
		s.wroteHeader = true
		s.status = http.StatusOK
	}
	s.writes++
	writeNum := s.writes
	hook := s.onWrite
	s.mu.Unlock()

	if hook != nil {
		if err := hook(writeNum, p); err != nil {
			return 0, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body.Write(p)
}

func (s *spyResponseWriter) Flush() {
	s.mu.Lock()
	if !s.wroteHeader {
		s.wroteHeader = true
		s.status = http.StatusOK
	}
	s.flushes++
	flushes := s.flushes
	data := append([]byte(nil), s.body.Bytes()...)
	hook := s.onFlush
	s.mu.Unlock()

	if hook != nil {
		hook(flushes, data)
	}
}

func (s *spyResponseWriter) assertUntouched(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.headerCalled || len(s.header) != 0 || s.wroteHeader || s.body.Len() != 0 || s.flushes != 0 {
		t.Fatalf("expected zero response writes, got headerCalled=%v headers=%v wroteHeader=%v status=%d flushes=%d body=%q",
			s.headerCalled, s.header, s.wroteHeader, s.status, s.flushes, s.body.String())
	}
}

func (s *spyResponseWriter) snapshot() (status int, wroteHeader bool, flushes int, headers http.Header, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, s.wroteHeader, s.flushes, s.header.Clone(), append([]byte(nil), s.body.Bytes()...)
}

type nonFlushingWriter struct {
	header      http.Header
	wroteHeader bool
	status      int
	body        bytes.Buffer
}

func (w *nonFlushingWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *nonFlushingWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.status = code
	}
}

func (w *nonFlushingWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.status = http.StatusOK
	}
	return w.body.Write(p)
}

func TestNewValidation(t *testing.T) {
	validURLs := []string{
		"https://api.openai.com/v1",
		"https://api.openai.com/v1/",
		"https://gateway.example.com:8443/openai/v1",
		"https://gateway.example.com:8443/openai/v1/",
		"https://[::1]:8443/v1",
		"http://127.0.0.1:8080/v1",
		"http://127.0.0.1:8080/v1/",
		"http://127.0.0.1/v1",
		"http://127.0.0.2:9000/v1",
		"http://[::1]:8080/v1",
		"http://[::1]/v1/",
		"http://127.0.0.1:8080",
		"http://127.0.0.1:8080/",
	}
	for _, raw := range validURLs {
		c, err := New(raw, "sk-valid-secret_123")
		if err != nil {
			t.Errorf("New(%q) unexpectedly failed: %v", raw, err)
			continue
		}
		if c == nil {
			t.Errorf("New(%q) returned nil client", raw)
		}
	}

	invalidURLs := []string{
		"",
		"   ",
		" https://api.openai.com/v1",
		"https://api.openai.com/v1 ",
		"https://api.openai.com/v1/a b",
		"://bad-url",
		"/v1",
		"ftp://api.openai.com/v1",
		"ws://127.0.0.1:8080/v1",
		"http://api.openai.com/v1",
		"http://localhost:8080/v1",
		"http://LOCALHOST/v1",
		"http://0.0.0.0:8080/v1",
		"http://10.0.0.1:8080/v1",
		"http://169.254.169.254/v1",
		"http://[::ffff:127.0.0.1]:8080/v1",
		"http://[::1%25lo0]:8080/v1",
		"http://[127.0.0.1]:8080/v1",
		"https:///v1",
		"https://:443/v1",
		"https://api.openai.com:/v1",
		"https://api.openai.com:0/v1",
		"https://api.openai.com:0443/v1",
		"https://api.openai.com:65536/v1",
		"https://api.openai.com:abc/v1",
		"https://user:pass@api.openai.com/v1",
		"https://user@api.openai.com/v1",
		"https://@api.openai.com/v1",
		"https://:pass@api.openai.com/v1",
		"https://api.openai.com/v1?foo=bar",
		"https://api.openai.com/v1?",
		"https://api.openai.com/v1#frag",
		"https://api.openai.com/v1#",
		"https://api.openai.com//",
		"https://api.openai.com/v1//",
		"https://api.openai.com/v1/../v2",
		"https://api.openai.com/v1/.",
		"https://api.openai.com/v1%2Ffoo",
		"https://api.openai.com\\evil/v1",
		"https:api.openai.com/v1",
	}
	for _, raw := range invalidURLs {
		if _, err := New(raw, "sk-valid-secret"); err == nil {
			t.Errorf("New(%q) accepted invalid base URL", raw)
		}
	}

	invalidSecrets := []string{
		"",
		"   ",
		"sk secret",
		"sk\tsecret",
		"sk\r\nX-Injected: 1",
		"sk\nsecret",
		"sk\x00secret",
		"sk\x7fsecret",
	}
	for _, secret := range invalidSecrets {
		_, err := New("https://api.openai.com/v1", secret)
		if err == nil {
			t.Errorf("New with invalid secret %q succeeded", secret)
			continue
		}
		if secret != "" && strings.Contains(err.Error(), secret) {
			t.Errorf("error leaked secret: %q", err.Error())
		}
	}
}

func TestForwardAuthPathAndJSON(t *testing.T) {
	const (
		secret      = "sk-upstream-secret-value"
		reqBody     = `{"model":"upstream-model","input":"hello","stream":false}`
		respPayload = "  {\"z\":1, \"a\":2.00, \"output\":[{\"type\":\"function_call\",\"call_id\":\"call_1\"}], \"usage\":{\"total_tokens\":42}}\n"
	)

	type captured struct {
		method      string
		path        string
		auth        string
		contentType string
		accept      string
		headers     http.Header
		body        string
	}

	cases := []struct {
		name     string
		suffix   string
		protocol string
		wantPath string
	}{
		{"responses_no_slash", "/v1", "responses", "/v1/responses"},
		{"responses_trailing_slash", "/v1/", "responses", "/v1/responses"},
		{"chat_no_slash", "/v1", "chat_completions", "/v1/chat/completions"},
		{"chat_trailing_slash", "/v1/", "chat_completions", "/v1/chat/completions"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCh := make(chan captured, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				gotCh <- captured{
					method:      r.Method,
					path:        r.URL.Path,
					auth:        r.Header.Get("Authorization"),
					contentType: r.Header.Get("Content-Type"),
					accept:      r.Header.Get("Accept"),
					headers:     r.Header.Clone(),
					body:        string(b),
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("X-Upstream-Secret", "must-not-leak")
				w.Header().Set("Set-Cookie", "sid=secret")
				w.Header().Set("X-Request-Id", "req_upstream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, respPayload)
			}))
			defer upstream.Close()

			client, err := New(upstream.URL+tc.suffix, secret)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			spy := newSpyResponseWriter()
			if err := client.Forward(t.Context(), spy, tc.protocol, []byte(reqBody)); err != nil {
				t.Fatalf("Forward: %v", err)
			}

			got := <-gotCh
			if got.method != http.MethodPost {
				t.Errorf("method = %q, want POST", got.method)
			}
			if got.path != tc.wantPath {
				t.Errorf("path = %q, want %q", got.path, tc.wantPath)
			}
			if got.auth != "Bearer "+secret {
				t.Errorf("Authorization = %q, want Bearer secret", got.auth)
			}
			if got.contentType != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got.contentType)
			}
			if got.accept != "application/json, text/event-stream" {
				t.Errorf("Accept = %q, want application/json, text/event-stream", got.accept)
			}
			allowedHeaders := map[string]bool{
				"Authorization":   true,
				"Content-Type":    true,
				"Accept":          true,
				"Content-Length":  true,
				"User-Agent":      true,
				"Accept-Encoding": true,
			}
			for k := range got.headers {
				if !allowedHeaders[k] {
					t.Errorf("unexpected upstream request header %q: %v", k, got.headers[k])
				}
			}
			if got.body != reqBody {
				t.Errorf("body = %q, want %q", got.body, reqBody)
			}

			status, wroteHeader, _, headers, body := spy.snapshot()
			if !wroteHeader || status != http.StatusOK {
				t.Fatalf("status = %d (wrote=%v), want 200", status, wroteHeader)
			}
			if ct := headers.Get("Content-Type"); ct != "application/json" {
				t.Errorf("response Content-Type = %q, want application/json", ct)
			}
			for _, leaked := range []string{"X-Upstream-Secret", "Set-Cookie", "X-Request-Id"} {
				if v := headers.Get(leaked); v != "" {
					t.Errorf("leaked upstream header %s = %q", leaked, v)
				}
			}
			if string(body) != respPayload {
				t.Errorf("response bytes = %q, want exact %q", string(body), respPayload)
			}
		})
	}

	t.Run("invalid_protocol_and_guards", func(t *testing.T) {
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()

		client, err := New(upstream.URL+"/v1", secret)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		for _, proto := range []string{"", "messages", "gemini", "Responses", "chat/completions", "/responses"} {
			spy := newSpyResponseWriter()
			if err := client.Forward(t.Context(), spy, proto, []byte(`{}`)); !errors.Is(err, turn.ErrInvalid) {
				t.Errorf("protocol %q: err = %v, want turn.ErrInvalid", proto, err)
			}
			spy.assertUntouched(t)
		}
		if hits.Load() != 0 {
			t.Fatalf("upstream hit %d times on invalid protocol", hits.Load())
		}

		var nilClient *Client
		spy := newSpyResponseWriter()
		if err := nilClient.Forward(t.Context(), spy, "responses", []byte(`{}`)); !errors.Is(err, turn.ErrUnavailable) {
			t.Errorf("nil client: err = %v, want turn.ErrUnavailable", err)
		}
		spy.assertUntouched(t)

		if err := client.Forward(t.Context(), nil, "responses", []byte(`{}`)); !errors.Is(err, turn.ErrUnavailable) {
			t.Errorf("nil writer: err = %v, want turn.ErrUnavailable", err)
		}
	})
}

func TestForwardGzipJSON(t *testing.T) {
	const payload = `{"id":"resp_gzip","status":"completed"}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		gz := gzip.NewWriter(w)
		_, _ = io.WriteString(gz, payload)
		_ = gz.Close()
	}))
	defer upstream.Close()

	client, err := New(upstream.URL+"/v1", "sk-test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	spy := newSpyResponseWriter()
	if err := client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`)); err != nil {
		t.Fatalf("Forward: %v", err)
	}
	status, _, _, headers, body := spy.snapshot()
	if status != http.StatusOK || string(body) != payload {
		t.Fatalf("status=%d body=%q, want 200 %q", status, string(body), payload)
	}
	if ce := headers.Get("Content-Encoding"); ce != "" {
		t.Fatalf("unexpected Content-Encoding = %q", ce)
	}
}

func TestForwardRealStreamingBeforeFinish(t *testing.T) {
	const (
		secret = "sk-stream-secret"
		chunk1 = "event: response.created\ndata: {\"type\":\"response.created\",\"id\":\"resp_1\"}\n\n"
		chunk2 = "event: response.completed\ndata: {\"type\":\"response.completed\",\"id\":\"resp_1\"}\n\n"
	)

	var releaseOnce sync.Once
	release := make(chan struct{})
	unlock := func() { releaseOnce.Do(func() { close(release) }) }

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("X-Upstream-Secret", "do-not-leak")
		w.WriteHeader(http.StatusOK)
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		_, _ = io.WriteString(w, chunk1)
		flusher.Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, chunk2)
		flusher.Flush()
	}))
	defer upstream.Close()
	defer unlock()

	client, err := New(upstream.URL+"/v1", secret)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	forwardErr := make(chan error, 1)
	frontend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwardErr <- client.Forward(r.Context(), w, "responses", []byte(`{"model":"gpt-5","stream":true}`))
	}))
	defer frontend.Close()

	resp, err := frontend.Client().Post(frontend.URL, "application/json", nil)
	if err != nil {
		t.Fatalf("frontend post: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}
	if got := resp.Header.Get("X-Upstream-Secret"); got != "" {
		t.Fatalf("leaked upstream header X-Upstream-Secret = %q", got)
	}

	gotChunk1 := make([]byte, len(chunk1))
	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(resp.Body, gotChunk1)
		readDone <- err
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("reading first chunk before upstream finish: %v", err)
		}
	case <-time.After(2 * time.Second):
		_ = resp.Body.Close()
		<-readDone
		t.Fatal("timed out waiting for streamed first chunk before upstream finished")
	}
	if string(gotChunk1) != chunk1 {
		t.Fatalf("first chunk = %q, want %q", string(gotChunk1), chunk1)
	}

	unlock()
	rest, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading remaining stream: %v", err)
	}
	if string(rest) != chunk2 {
		t.Fatalf("second chunk = %q, want %q", string(rest), chunk2)
	}

	select {
	case err := <-forwardErr:
		if err != nil {
			t.Fatalf("Forward returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Forward to return")
	}
}

func TestForwardSSEVariants(t *testing.T) {
	t.Run("trickled_sse_prefix", func(t *testing.T) {
		const (
			part1 = "da"
			part2 = "ta: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"
			part3 = "data: [DONE]\n\n"
		)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, part1)
			flusher.Flush()
			_, _ = io.WriteString(w, part2)
			flusher.Flush()
			_, _ = io.WriteString(w, part3)
			flusher.Flush()
		}))
		defer upstream.Close()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		spy := newSpyResponseWriter()
		if err := client.Forward(t.Context(), spy, "chat_completions", []byte(`{"model":"m","stream":true}`)); err != nil {
			t.Fatalf("Forward: %v", err)
		}
		status, _, flushes, _, body := spy.snapshot()
		if status != http.StatusOK || flushes < 1 || string(body) != part1+part2+part3 {
			t.Fatalf("status=%d flushes=%d body=%q", status, flushes, string(body))
		}
	})

	t.Run("comment_first_and_non_flushing_writer", func(t *testing.T) {
		const stream = "\xef\xbb\xbf: keepalive\n\ndata: [DONE]\n\n"
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, stream)
		}))
		defer upstream.Close()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		w := &nonFlushingWriter{}
		if err := client.Forward(t.Context(), w, "chat_completions", []byte(`{"model":"m","stream":true}`)); err != nil {
			t.Fatalf("Forward: %v", err)
		}
		if w.status != http.StatusOK || w.body.String() != stream {
			t.Fatalf("status=%d body=%q, want 200 %q", w.status, w.body.String(), stream)
		}
	})
}

func TestForwardSSEBackpressureAndPartialFailure(t *testing.T) {
	t.Run("partial_failure_after_flush", func(t *testing.T) {
		const first = "data: {\"delta\":\"partial\"}\n\n"
		var once sync.Once
		firstFlushed := make(chan struct{})
		signalFlushed := func() { once.Do(func() { close(firstFlushed) }) }

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, first)
			flusher.Flush()
			select {
			case <-firstFlushed:
			case <-r.Context().Done():
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				return
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				return
			}
			_ = conn.Close()
		}))
		defer upstream.Close()
		defer signalFlushed()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		spy := newSpyResponseWriter()
		spy.onFlush = func(flushes int, _ []byte) {
			if flushes == 1 {
				signalFlushed()
			}
		}

		err = client.Forward(t.Context(), spy, "chat_completions", []byte(`{"model":"m","stream":true}`))
		if !errors.Is(err, turn.ErrUnavailable) {
			t.Fatalf("err = %v, want turn.ErrUnavailable", err)
		}
		status, wroteHeader, flushes, _, body := spy.snapshot()
		if !wroteHeader || status != http.StatusOK || flushes < 1 || string(body) != first {
			t.Fatalf("status=%d wroteHeader=%v flushes=%d body=%q", status, wroteHeader, flushes, string(body))
		}
	})

	t.Run("backpressure", func(t *testing.T) {
		chunk1 := "data: start\n\n"
		chunk2 := "data: " + strings.Repeat("a", 64*1024) + "\n\n"
		chunk3 := "data: end\n\n"

		var seenOnce, allowOnce sync.Once
		chunk1Seen := make(chan struct{})
		write2Blocked := make(chan struct{})
		allowWrite2 := make(chan struct{})
		signalChunk1 := func() { seenOnce.Do(func() { close(chunk1Seen) }) }
		releaseWrite2 := func() { allowOnce.Do(func() { close(allowWrite2) }) }

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, chunk1)
			flusher.Flush()
			select {
			case <-chunk1Seen:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, chunk2)
			flusher.Flush()
			_, _ = io.WriteString(w, chunk3)
			flusher.Flush()
		}))
		defer upstream.Close()
		defer signalChunk1()
		defer releaseWrite2()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		var blockOnce sync.Once
		spy := newSpyResponseWriter()
		spy.onFlush = func(flushes int, _ []byte) {
			if flushes == 1 {
				signalChunk1()
			}
		}
		spy.onWrite = func(writeNum int, _ []byte) error {
			if writeNum == 2 {
				blockOnce.Do(func() { close(write2Blocked) })
				<-allowWrite2
			}
			return nil
		}

		done := make(chan error, 1)
		go func() {
			done <- client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m","stream":true}`))
		}()

		select {
		case <-write2Blocked:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for second SSE write")
		}

		select {
		case err := <-done:
			t.Fatalf("Forward returned early while downstream write was blocked: %v", err)
		case <-time.After(30 * time.Millisecond):
		}

		_, _, flushesBefore, _, _ := spy.snapshot()
		if flushesBefore != 1 {
			t.Fatalf("flushes while write 2 blocked = %d, want 1", flushesBefore)
		}

		releaseWrite2()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Forward: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Forward to finish")
		}

		status, _, flushesAfter, _, body := spy.snapshot()
		if status != http.StatusOK || flushesAfter < 3 {
			t.Fatalf("status=%d flushes=%d", status, flushesAfter)
		}
		if string(body) != chunk1+chunk2+chunk3 {
			t.Fatalf("body length = %d, want %d", len(body), len(chunk1)+len(chunk2)+len(chunk3))
		}
	})

	t.Run("downstream_write_error_stops_stream", func(t *testing.T) {
		var testDoneOnce sync.Once
		testDone := make(chan struct{})
		closeTestDone := func() { testDoneOnce.Do(func() { close(testDone) }) }
		upstreamStopped := make(chan struct{})

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(upstreamStopped)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, "data: 1\n\n")
			flusher.Flush()
			select {
			case <-r.Context().Done():
			case <-testDone:
			}
		}))
		defer upstream.Close()
		defer closeTestDone()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		spy := newSpyResponseWriter()
		spy.onWrite = func(_ int, _ []byte) error {
			return errors.New("raw downstream broken pipe")
		}

		err = client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m","stream":true}`))
		if !errors.Is(err, turn.ErrUnavailable) {
			t.Fatalf("err = %v, want turn.ErrUnavailable", err)
		}
		if strings.Contains(err.Error(), "broken pipe") {
			t.Fatalf("leaked raw write error: %v", err)
		}
		select {
		case <-upstreamStopped:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream handler did not stop after downstream write error")
		}
	})
}

func TestForwardContextCancellation(t *testing.T) {
	t.Run("pre_canceled", func(t *testing.T) {
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		spy := newSpyResponseWriter()
		err = client.Forward(ctx, spy, "responses", []byte(`{"model":"m"}`))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if hits.Load() != 0 {
			t.Fatalf("upstream hits = %d, want 0", hits.Load())
		}
		spy.assertUntouched(t)
	})

	t.Run("canceled_before_headers", func(t *testing.T) {
		started := make(chan struct{})
		upstreamCanceled := make(chan struct{})
		testDone := make(chan struct{})

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Drain the request so the HTTP/1 server can observe peer disconnects.
			_, _ = io.Copy(io.Discard, r.Body)
			close(started)
			select {
			case <-r.Context().Done():
				close(upstreamCanceled)
			case <-testDone:
			}
		}))
		defer upstream.Close()
		defer close(testDone)

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		spy := newSpyResponseWriter()
		done := make(chan error, 1)
		go func() {
			done <- client.Forward(ctx, spy, "responses", []byte(`{"model":"m"}`))
		}()

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream never received request")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Forward did not exit after cancellation")
		}
		spy.assertUntouched(t)

		select {
		case <-upstreamCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream handler did not observe cancellation")
		}
	})

	t.Run("canceled_before_first_sse_byte", func(t *testing.T) {
		headersSent := make(chan struct{})
		upstreamCanceled := make(chan struct{})
		testDone := make(chan struct{})

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			close(headersSent)
			select {
			case <-r.Context().Done():
				close(upstreamCanceled)
			case <-testDone:
			}
		}))
		defer upstream.Close()
		defer close(testDone)

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		spy := newSpyResponseWriter()
		done := make(chan error, 1)
		go func() {
			done <- client.Forward(ctx, spy, "responses", []byte(`{"model":"m","stream":true}`))
		}()

		select {
		case <-headersSent:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream never sent headers")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Forward did not exit after cancellation")
		}
		spy.assertUntouched(t)

		select {
		case <-upstreamCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream handler did not observe cancellation")
		}
	})

	t.Run("canceled_mid_sse_stream", func(t *testing.T) {
		const first = "data: {\"delta\":\"one\"}\n\n"
		upstreamCanceled := make(chan struct{})
		testDone := make(chan struct{})

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, first)
			flusher.Flush()
			select {
			case <-r.Context().Done():
				close(upstreamCanceled)
			case <-testDone:
			}
		}))
		defer upstream.Close()
		defer close(testDone)

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		spy := newSpyResponseWriter()
		spy.onFlush = func(flushes int, _ []byte) {
			if flushes == 1 {
				cancel()
			}
		}

		err = client.Forward(ctx, spy, "responses", []byte(`{"model":"m","stream":true}`))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		_, _, _, _, body := spy.snapshot()
		if string(body) != first {
			t.Fatalf("body = %q, want %q", string(body), first)
		}
		select {
		case <-upstreamCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream handler did not observe mid-stream cancellation")
		}
	})

	t.Run("deadline_exceeded", func(t *testing.T) {
		testDone := make(chan struct{})
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-testDone:
			}
		}))
		defer upstream.Close()
		defer close(testDone)

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		spy := newSpyResponseWriter()
		err = client.Forward(ctx, spy, "responses", []byte(`{"model":"m"}`))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		spy.assertUntouched(t)
	})
}

func TestForwardRedirectsRejected(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"hijacked":true}`)
	}))
	defer target.Close()

	for _, code := range []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	} {
		var upstreamHits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamHits.Add(1)
			w.Header().Set("Location", target.URL+"/v1/responses")
			w.Header().Set("X-Redirect-Secret", "do-not-leak")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, "redirect body secret")
		}))

		client, err := New(upstream.URL+"/v1", "sk-never-forward-on-redirect")
		if err != nil {
			upstream.Close()
			t.Fatalf("New: %v", err)
		}
		spy := newSpyResponseWriter()
		err = client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`))
		upstream.Close()

		if !errors.Is(err, turn.ErrUnavailable) {
			t.Errorf("redirect %d: err = %v, want turn.ErrUnavailable", code, err)
		}
		if upstreamHits.Load() != 1 {
			t.Errorf("redirect %d: upstream hits = %d, want 1", code, upstreamHits.Load())
		}
		spy.assertUntouched(t)
	}

	if targetHits.Load() != 0 {
		t.Fatalf("redirect target was contacted %d times, want 0", targetHits.Load())
	}
}

func TestForwardStatusMappingAndNoLeak(t *testing.T) {
	const (
		secret     = "sk-upstream-key-123"
		secretBody = `{"error":{"message":"SUPER_SECRET_UPSTREAM_FAILURE"}}`
	)

	cases := []struct {
		status int
		want   error
	}{
		{http.StatusBadRequest, turn.ErrInvalid},
		{http.StatusUnprocessableEntity, turn.ErrInvalid},
		{http.StatusTooManyRequests, turn.ErrBusy},
		{http.StatusCreated, turn.ErrUnavailable},
		{http.StatusNoContent, turn.ErrUnavailable},
		{http.StatusUnauthorized, turn.ErrUnavailable},
		{http.StatusForbidden, turn.ErrUnavailable},
		{http.StatusNotFound, turn.ErrUnavailable},
		{http.StatusMethodNotAllowed, turn.ErrUnavailable},
		{http.StatusInternalServerError, turn.ErrUnavailable},
		{http.StatusBadGateway, turn.ErrUnavailable},
		{http.StatusServiceUnavailable, turn.ErrUnavailable},
		{http.StatusGatewayTimeout, turn.ErrUnavailable},
	}

	for _, tc := range cases {
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Upstream-Leak", "sensitive")
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(tc.status)
			if tc.status != http.StatusNoContent {
				_, _ = io.WriteString(w, secretBody)
			}
		}))

		client, err := New(upstream.URL+"/v1", secret)
		if err != nil {
			upstream.Close()
			t.Fatalf("New: %v", err)
		}
		spy := newSpyResponseWriter()
		err = client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`))
		upstream.Close()

		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
		wantUpstreamInvalid := tc.status == http.StatusBadRequest || tc.status == http.StatusUnprocessableEntity
		if errors.Is(err, turn.ErrUpstreamInvalid) != wantUpstreamInvalid {
			t.Errorf("status %d: ErrUpstreamInvalid = %v, want %v (err=%v)", tc.status, errors.Is(err, turn.ErrUpstreamInvalid), wantUpstreamInvalid, err)
		}
		if hits.Load() != 1 {
			t.Errorf("status %d: hits = %d, want 1 (no retries)", tc.status, hits.Load())
		}
		if strings.Contains(err.Error(), "SUPER_SECRET_UPSTREAM_FAILURE") || strings.Contains(err.Error(), secret) {
			t.Errorf("status %d: error leaked upstream detail: %q", tc.status, err.Error())
		}
		spy.assertUntouched(t)
	}
}

func TestForwardInvalidResponses(t *testing.T) {
	cases := []struct {
		name         string
		maxJSONBytes int64
		handler      http.HandlerFunc
	}{
		{
			name: "missing_content_type",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = nil
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"ok":true}`)
			},
		},
		{
			name: "html_content_type",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `<html><body>bad gateway</body></html>`)
			},
		},
		{
			name: "plain_text_content_type",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"ok":true}`)
			},
		},
		{
			name: "duplicate_content_type",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Add("Content-Type", "application/json")
				w.Header().Add("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"ok":true}`)
			},
		},
		{
			name: "unsupported_charset",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json; charset=iso-8859-1")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"ok":true}`)
			},
		},
		{
			name: "unsupported_content_encoding",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Encoding", "br")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"ok":true}`)
			},
		},
		{
			name: "empty_json_body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
			},
		},
		{
			name: "truncated_json_body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"id":"resp_1"`)
			},
		},
		{
			name: "concatenated_json_objects",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"a":1}{"b":2}`)
			},
		},
		{
			name: "non_object_json_null",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `null`)
			},
		},
		{
			name: "non_object_json_array",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `[1,2,3]`)
			},
		},
		{
			name:         "oversized_json_content_length",
			maxJSONBytes: 32,
			handler: func(w http.ResponseWriter, r *http.Request) {
				body := `{"data":"` + strings.Repeat("x", 64) + `"}`
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", "75")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, body)
			},
		},
		{
			name:         "oversized_json_chunked",
			maxJSONBytes: 32,
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				_, _ = io.WriteString(w, `{"data":"`+strings.Repeat("x", 64)+`"}`)
			},
		},
		{
			name: "empty_sse_body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
			},
		},
		{
			name: "sse_with_json_error_payload",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"error":{"message":"leaked"}}`)
			},
		},
		{
			name: "sse_with_html_payload",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `<html>502 Bad Gateway</html>`)
			},
		},
		{
			name: "sse_with_plain_error_line",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "Error: upstream crashed\n\n")
			},
		},
		{
			name: "sse_incomplete_prefix_eof",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "dat")
			},
		},
		{
			name: "sse_excessive_blank_lines",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, strings.Repeat("\n", maxSSEProbeBytes+16))
			},
		},
		{
			name: "sse_drop_before_first_byte",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				hj, ok := w.(http.Hijacker)
				if !ok {
					return
				}
				conn, _, err := hj.Hijack()
				if err != nil {
					return
				}
				_ = conn.Close()
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(tc.handler)
			defer upstream.Close()

			client, err := New(upstream.URL+"/v1", "sk-test")
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if tc.maxJSONBytes > 0 {
				client.maxJSONBytes = tc.maxJSONBytes
			}
			spy := newSpyResponseWriter()
			err = client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`))
			if !errors.Is(err, turn.ErrUnavailable) {
				t.Fatalf("err = %v, want turn.ErrUnavailable", err)
			}
			spy.assertUntouched(t)
		})
	}

	t.Run("json_exact_limit_succeeds", func(t *testing.T) {
		const exact = `{"id":"resp_exact"}`
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, exact)
		}))
		defer upstream.Close()

		client, err := New(upstream.URL+"/v1", "sk-test")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		client.maxJSONBytes = int64(len(exact))
		spy := newSpyResponseWriter()
		if err := client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`)); err != nil {
			t.Fatalf("Forward at exact limit failed: %v", err)
		}
		_, _, _, _, body := spy.snapshot()
		if string(body) != exact {
			t.Fatalf("body = %q, want %q", string(body), exact)
		}
	})
}

func TestForwardNoRetryOnConnectionDrop(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer upstream.Close()

	client, err := New(upstream.URL+"/v1", "sk-test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	spy := newSpyResponseWriter()
	err = client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`))
	if !errors.Is(err, turn.ErrUnavailable) {
		t.Fatalf("err = %v, want turn.ErrUnavailable", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1 (no automatic retry)", hits.Load())
	}
	spy.assertUntouched(t)
}

func TestForwardIgnoresEnvProxy(t *testing.T) {
	var proxyHits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("ALL_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	client, err := New(upstream.URL+"/v1", "sk-test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	spy := newSpyResponseWriter()
	if err := client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`)); err != nil {
		t.Fatalf("Forward failed with proxy env set: %v", err)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("env proxy was contacted %d times, want 0", proxyHits.Load())
	}
}

func TestForwardHTTPSAndTransportDefaults(t *testing.T) {
	if defaultTransport.Proxy != nil {
		t.Fatal("defaultTransport.Proxy must be nil")
	}
	if defaultTransport.DialContext == nil {
		t.Fatal("defaultTransport.DialContext must be configured")
	}
	if defaultTransport.TLSHandshakeTimeout <= 0 || defaultTransport.IdleConnTimeout <= 0 || defaultTransport.ExpectContinueTimeout <= 0 {
		t.Fatalf("expected positive transport timeouts: tls=%v idle=%v expect=%v",
			defaultTransport.TLSHandshakeTimeout, defaultTransport.IdleConnTimeout, defaultTransport.ExpectContinueTimeout)
	}
	if defaultHTTPClient.CheckRedirect == nil {
		t.Fatal("defaultHTTPClient.CheckRedirect must be set")
	}

	const payload = `{"id":"resp_tls","status":"completed"}`
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, payload)
	}))
	defer upstream.Close()

	client, err := New(upstream.URL+"/v1", "sk-tls-secret")
	if err != nil {
		t.Fatalf("New(%q): %v", upstream.URL+"/v1", err)
	}
	baseTr, ok := upstream.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected test transport %T", upstream.Client().Transport)
	}
	tr := defaultTransport.Clone()
	tr.TLSClientConfig = baseTr.TLSClientConfig.Clone()
	defer tr.CloseIdleConnections()
	client.httpClient = &http.Client{
		Transport:     tr,
		CheckRedirect: defaultHTTPClient.CheckRedirect,
	}

	spy := newSpyResponseWriter()
	if err := client.Forward(t.Context(), spy, "responses", []byte(`{"model":"m"}`)); err != nil {
		t.Fatalf("HTTPS Forward: %v", err)
	}
	status, _, _, _, body := spy.snapshot()
	if status != http.StatusOK || string(body) != payload {
		t.Fatalf("status=%d body=%q, want 200 %q", status, string(body), payload)
	}
}
