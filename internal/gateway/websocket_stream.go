package gateway

import (
	"bytes"
	"encoding/json"

	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/observe"
)

// The dispatcher produces SSE for both native and CLI routes. Forward deltas
// immediately and keep only one bounded terminal event until dispatch returns.
type socketStream struct {
	headers  http.Header
	status   int
	decoder  observe.SSEDecoder
	send     func([]byte) error
	terminal []byte
	invalid  bool
}

func (s *responseSocket) turn(dispatch http.Handler, r *http.Request) (terminal []byte) {
	out := &socketStream{headers: make(http.Header), send: s.write}
	defer func() {
		// The HTTP path aborts an already-started direct stream on truncation.
		if v := recover(); v != nil {
			if v != http.ErrAbortHandler {
				panic(v)
			}
			terminal = socketError(502, "stream_interrupted")
		}
	}()
	dispatch.ServeHTTP(out, r)
	if out.status >= 400 {
		return socketError(out.status, "request_failed")
	}
	if out.invalid || out.terminal == nil {
		return socketError(502, "stream_interrupted")
	}
	return out.terminal
}

func (w *socketStream) Header() http.Header  { return w.headers }
func (w *socketStream) WriteHeader(code int) { w.status = code }
func (w *socketStream) Flush()               {}

func (w *socketStream) Write(data []byte) (int, error) {
	if w.status != http.StatusOK {
		return len(data), nil
	}
	if !strings.HasPrefix(w.headers.Get("Content-Type"), "text/event-stream") {
		w.invalid = true
		return len(data), nil
	}
	err := w.decoder.Feed(data, func(body []byte) error {
		if w.invalid || bytes.Equal(bytes.TrimSpace(body), []byte("[DONE]")) {
			return nil
		}
		var frame struct {
			Type string `json:"type"`
		}
		if w.terminal != nil || !utf8.Valid(body) || json.Unmarshal(body, &frame) != nil || frame.Type == "" {
			w.invalid = true
			return nil
		}
		switch frame.Type {
		case "response.completed", "response.failed", "response.incomplete", "response.cancelled", "error":
			w.terminal = bytes.Clone(body)
			return nil
		default:
			return w.send(body)
		}
	})
	if err != nil {
		w.invalid = true
		return 0, err
	}
	return len(data), nil
}
