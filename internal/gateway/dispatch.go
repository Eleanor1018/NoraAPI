package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Never append a second JSON error to an already started response.
type responseWriter struct {
	http.ResponseWriter
	started bool
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *responseWriter) WriteHeader(code int) {
	w.started = true
	w.ResponseWriter.WriteHeader(code)
}
func (w *responseWriter) Write(b []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(b)
}

func (g *Gateway) dispatch(seat, protocol string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, responses.MaxBodyBytes))
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				publicError(w, r, http.StatusRequestEntityTooLarge)
			} else {
				publicError(w, r, http.StatusBadRequest)
			}
			return
		}
		// Resolve the public model before applying any CLI-specific validation.
		// Reject alternate casing to avoid a parser disagreement on the route.
		var fields map[string]json.RawMessage
		var model string
		if json.Unmarshal(body, &fields) != nil || fields == nil {
			protocolError(w, r, turn.ErrInvalid)
			return
		}
		if protocol == backend.Gemini {
			name, op, _ := strings.Cut(r.PathValue("operation"), ":")
			if !identifier.MatchString(name) || (op != "generateContent" && op != "streamGenerateContent") || fields["model"] != nil || (op == "streamGenerateContent" && r.URL.Query().Get("alt") != "sse") {
				publicError(w, r, 400)
				return
			}
			model = name
		} else if json.Unmarshal(fields["model"], &model) != nil || strings.TrimSpace(model) == "" {
			protocolError(w, r, turn.ErrInvalid)
			return
		}
		for k := range fields {
			if k != "model" && strings.EqualFold(k, "model") {
				protocolError(w, r, turn.ErrInvalid)
				return
			}
		}
		g.mu.RLock()
		route, ok := g.backends.Resolve(seat, model)
		g.mu.RUnlock()
		if !ok || route.Protocol != protocol {
			protocolError(w, r, turn.ErrModel)
			return
		}
		if route.Kind == scheduler.API && !foreground(fields, protocol) {
			protocolError(w, r, turn.ErrInvalid)
			return
		}
		// Canonicalize the top-level object. In particular duplicated 'model'
		// keys can never authorize one model while forwarding another.
		if protocol != backend.Gemini {
			fields["model"], _ = json.Marshal(route.UpstreamModel)
		}
		body, err = json.Marshal(fields)
		if err != nil {
			protocolError(w, r, turn.ErrInvalid)
			return
		}
		out := &responseWriter{ResponseWriter: w}
		err = g.pool.Run(r.Context(), seat, model, responses.SessionHint(r.Header), func(id string) error {
			g.mu.RLock()
			authorized := g.keys[auth.Platform(r)] == seat
			endpoint := g.backends.Endpoint(id)
			g.mu.RUnlock()
			if !authorized {
				publicError(out, r, 401)
				return turn.ErrInvalid
			}
			return endpoint.Execute(out, r, body, &telemetry.Record{StartedAt: time.Now()})
		})
		if errors.Is(err, turn.ErrQuota) && g.persistPause(seat) != nil {
			log.Print("quota pause could not be persisted")
		}
		if err == nil || errors.Is(err, context.Canceled) {
			return
		}
		if out.started && route.Kind == scheduler.API && !errors.Is(err, turn.ErrInvalid) {
			// The native stream has no synthetic error envelope. Reset the
			// transport after releasing the lease instead of signaling success.
			panic(http.ErrAbortHandler)
		}
		if !out.started {
			protocolError(w, r, err)
		}
	}
}

// A direct lease only covers synchronous generation. This gateway does not
// expose upstream job polling or retrieval of stored conversations.
func foreground(fields map[string]json.RawMessage, protocol string) bool {
	for _, k := range []string{"background", "store"} {
		v := fields[k]
		if len(v) > 0 && string(v) != "false" && string(v) != "null" {
			return false
		}
	}
	if protocol == backend.Responses {
		for _, k := range []string{"previous_response_id", "conversation", "prompt"} {
			if v := fields[k]; len(v) > 0 && string(v) != "null" && string(v) != `""` {
				return false
			}
		}
		fields["store"] = json.RawMessage("false")
	}
	return true
}
