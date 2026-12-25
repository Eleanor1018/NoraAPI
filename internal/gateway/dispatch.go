package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/observe"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func (g *Gateway) dispatch(seat, protocol string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := g.begin(w, r, seat, protocol)
		w = out
		rec := &out.record
		if r.URL.Path == "/v1/messages/count_tokens" {
			rec = nil
		} else {
			defer g.saveRequest(out)
		}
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
		digest := auth.Platform(r)
		g.mu.RLock()
		k, reason := g.authorize(digest)
		route, ok := g.backends.Resolve(seat, model)
		g.mu.RUnlock()
		if k == nil {
			out.record.Reason = reason
			publicError(w, r, 401)
			return
		}
		if !ok || route.Protocol != protocol {
			out.record.Reason = "model_unavailable"
			protocolError(w, r, turn.ErrModel)
			return
		}
		out.record.Model, out.record.Provider, out.record.Kind = model, route.Provider, route.Kind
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
		admitted := false
		err = g.pool.RunObserved(r.Context(), seat, model, k.session(responses.SessionHint(r.Header)), rec, func(id string) error {
			admitted = true
			g.mu.RLock()
			authorized, reason := g.authorize(digest)
			endpoint := g.backends.Endpoint(id)
			g.mu.RUnlock()
			if authorized == nil {
				out.record.Reason = reason
				publicError(out, r, 401)
				return turn.ErrInvalid
			}
			if rec != nil && route.Kind == scheduler.API {
				out.observer = observe.New(protocol)
			}
			execErr := endpoint.Execute(out, r, body, &out.record)
			if r.Context().Err() != nil && !errors.Is(execErr, turn.ErrQuota) {
				execErr = r.Context().Err()
			} else if execErr == nil {
				execErr = out.writeErr
			}
			out.finish(execErr)
			return execErr
		})
		if err != nil && !admitted {
			out.finish(err)
		}
		if errors.Is(err, turn.ErrQuota) && g.persistPause(seat) != nil {
			log.Print("quota pause could not be persisted")
		}
		if err == nil || errors.Is(err, context.Canceled) {
			return
		}
		if out.record.Status != 0 && route.Kind == scheduler.API && !errors.Is(err, turn.ErrInvalid) {
			// The native stream has no synthetic error envelope. Reset the
			// transport after releasing the lease instead of signaling success.
			panic(http.ErrAbortHandler)
		}
		if out.record.Status == 0 {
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
