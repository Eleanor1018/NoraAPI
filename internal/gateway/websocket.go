package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/coder/websocket"
)

// Each message re-enters the same HTTP dispatch handler. The connection holds
// neither a runner lease nor a reference to a previously authorized key.
func (g *Gateway) responsesSocket(seat string) http.HandlerFunc {
	dispatch := g.dispatch(seat, backend.Responses)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			w.WriteHeader(http.StatusUpgradeRequired)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(responses.MaxBodyBytes)
		// After hijack, http.Request.Context is no longer tied to the socket.
		g.mu.RLock()
		parent := g.monitor
		g.mu.RUnlock()
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
		defer cancel()

		socket := &responseSocket{conn: c, ctx: ctx}
		frames := make(chan []byte, 1)
		go func() {
			defer cancel()
			socket.read(frames)
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case frame := <-frames:
				if ctx.Err() != nil {
					return
				}
				g.mu.RLock()
				key, _ := g.authorize(auth.Platform(r), "")
				g.mu.RUnlock()
				if key == nil || key.Seat != seat {
					_ = socket.write(socketError(401, "unauthorized"))
					return
				}
				body, code := socketBody(frame)
				var terminal []byte
				if code != "" {
					terminal = socketError(400, code)
				} else {
					req := r.Clone(ctx)
					req.Method = http.MethodPost
					req.Header.Set("Content-Type", "application/json")
					req.Body = io.NopCloser(bytes.NewReader(body))
					req.ContentLength = int64(len(body))
					terminal = socket.turn(dispatch, req)
				}
				// Publish the terminal only after dispatch released its leases.
				socket.active.Store(false)
				if socket.write(terminal) != nil {
					return
				}
			}
		}
	}
}

type responseSocket struct {
	conn   *websocket.Conn
	ctx    context.Context
	active atomic.Bool
}

// Keep reading during generation. A peer disconnect must cancel the current
// request even if the model has not sent its first output yet.
func (s *responseSocket) read(frames chan<- []byte) {
	for {
		typ, data, err := s.conn.Read(s.ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText || !utf8.Valid(data) {
			_ = s.conn.Close(websocket.StatusUnsupportedData, "expected UTF-8 JSON")
			return
		}
		if !s.active.CompareAndSwap(false, true) {
			if s.write(socketError(409, "response_in_progress")) != nil {
				return
			}
			continue
		}
		frames <- data
	}
}

func (s *responseSocket) write(body []byte) error {
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageText, body)
}

func socketBody(frame []byte) ([]byte, string) {
	var fields map[string]json.RawMessage
	var op string
	if json.Unmarshal(frame, &fields) != nil || json.Unmarshal(fields["type"], &op) != nil || op != "response.create" {
		return nil, "invalid_request"
	}
	if prev := fields["previous_response_id"]; len(prev) > 0 && string(prev) != "null" && string(prev) != `""` {
		return nil, "previous_response_not_found"
	}
	// Never convert an explicit prewarm or background request to inference.
	for key, v := range fields {
		switch folded := strings.ToLower(key); folded {
		case "type", "stream", "generate", "previous_response_id", "background", "store", "conversation", "prompt", "input":
			if key != folded {
				return nil, "invalid_request"
			}
		}
		if (key == "generate" || key == "stream") && string(v) != "true" {
			return nil, "unsupported_parameter"
		}
	}
	if !foreground(fields, backend.Responses) {
		return nil, "unsupported_parameter"
	}
	if input := fields["input"]; len(input) == 0 || (input[0] != '"' && input[0] != '[') {
		return nil, "invalid_request"
	}
	delete(fields, "type")
	delete(fields, "generate")
	fields["stream"] = json.RawMessage("true")
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, "invalid_request"
	}
	return body, ""
}

func socketError(status int, code string) []byte {
	typ := "invalid_request_error"
	if status >= 500 {
		typ = "server_error"
	} else if status == 429 {
		typ = "rate_limit_error"
	}
	b, _ := json.Marshal(map[string]any{"type": "error", "status": status, "error": map[string]string{
		"code": code, "type": typ, "message": http.StatusText(status),
	}})
	return b
}
