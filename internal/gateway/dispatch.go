package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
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
				reject(w, http.StatusRequestEntityTooLarge)
			} else {
				reject(w, http.StatusBadRequest)
			}
			return
		}
		// Resolve the public model before applying any CLI-specific validation.
		// Reject alternate casing to avoid a parser disagreement on the route.
		var fields map[string]json.RawMessage
		var model string
		if json.Unmarshal(body, &fields) != nil || json.Unmarshal(fields["model"], &model) != nil || strings.TrimSpace(model) == "" {
			responses.WriteError(w, turn.ErrInvalid)
			return
		}
		for k := range fields {
			if k != "model" && strings.EqualFold(k, "model") {
				responses.WriteError(w, turn.ErrInvalid)
				return
			}
		}
		route, ok := g.backends.Resolve(seat, model)
		if !ok || route.Protocol != protocol {
			responses.WriteError(w, turn.ErrModel)
			return
		}
		// Canonicalize the top-level object. In particular duplicated 'model'
		// keys can never authorize one model while forwarding another.
		fields["model"], _ = json.Marshal(route.UpstreamModel)
		body, err = json.Marshal(fields)
		if err != nil {
			responses.WriteError(w, turn.ErrInvalid)
			return
		}
		out := &responseWriter{ResponseWriter: w}
		err = g.pool.Run(r.Context(), seat, model, responses.SessionHint(r.Header), func(id string) error {
			return g.backends.Endpoint(id).Execute(out, r, body)
		})
		if err != nil && !out.started && !errors.Is(err, context.Canceled) {
			responses.WriteError(w, err)
		}
	}
}
