package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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
		countOnly := r.URL.Path == "/v1/messages/count_tokens"
		if countOnly {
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
		a, reason := g.admit(digest, model, protocol, fields, countOnly)
		if reason != "" {
			if a.route.Kind != "" {
				out.record.Model, out.record.Provider, out.record.Kind = model, a.route.Provider, a.route.Kind
			}
			out.deny(r, reason)
			return
		}
		defer g.releaseKey(a.key)
		route := a.route
		out.record.Model, out.record.Provider, out.record.Kind = model, route.Provider, route.Kind
		handled := false
		var target *backend.Target
		check := func(id string) error {
			var reason string
			target, reason = g.dispatchTarget(a, digest, model, protocol, id)
			if reason != "" {
				handled = true
				out.deny(r, reason)
				return turn.ErrInvalid
			}
			return nil
		}
		routing := scheduler.Routing{Seat: seat, Model: model, Project: a.key.Project, Require: a.require,
			Thread:   a.key.session(responses.SessionHint(r.Header)),
			Affinity: a.key.session(responses.ReuseHint(r.Header)),
		}
		if route.Kind == scheduler.Runner {
			routing.Workload = runnerWorkload(protocol, fields, r.PathValue("operation"), len(body))
		}
		if route.Kind == scheduler.Runner && (route.Provider == "codex" || route.Provider == "antigravity" || route.Provider == "claude") {
			session := runnerScope(digest, a.key, protocol, model, responses.ReuseHint(r.Header))
			routing.Thread, routing.Affinity = session, session
			if route.Provider == "codex" && session != "" {
				routing.ResultID = runnerResult(protocol, fields)
			} else if route.Provider != "codex" && (protocol == backend.Responses || protocol == backend.Anthropic) {
				calls, valid := nativeResults(protocol, fields)
				if !valid || (a.require != 0 && session == "") || (len(calls) > 0 && a.require == 0) {
					out.deny(r, "invalid_request")
					return
				}
				if n := len(calls); n != 0 {
					routing.ResultID, routing.PriorCalls = calls[n-1], calls[:n-1]
				}
			}
			if session != "" {
				r = backend.WithRunnerScope(r, session)
				routing.CallID = new(string)
				r = backend.WithRunnerCall(r, routing.CallID)
			}
		}
		err = g.pool.Schedule(r.Context(), routing, rec, check, func(string) error {
			handled = true
			// Canonicalize duplicate model fields and bind the selected replica.
			if protocol != backend.Gemini {
				fields["model"], _ = json.Marshal(target.UpstreamModel)
			}
			payload, err := json.Marshal(fields)
			if err != nil {
				protocolError(out, r, turn.ErrInvalid)
				return turn.ErrInvalid
			}
			if rec != nil && route.Kind == scheduler.API {
				out.observer = observe.New(protocol)
			}
			execErr := target.Execute(out, r, payload, &out.record)
			if r.Context().Err() != nil && !turn.AffectsAdmission(execErr) {
				execErr = r.Context().Err()
			} else if execErr == nil {
				execErr = out.writeErr
			}
			out.finish(execErr)
			return execErr
		})
		if err != nil && !handled {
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

// Scope the hint before it enters the scheduler or crosses the worker boundary.
// Include the credential digest even for legacy keys without a public ID.
func runnerScope(digest auth.Digest, k *accessKey, protocol, model, hint string) string {
	if hint == "" {
		return ""
	}
	mac := hmac.New(sha256.New, digest[:])
	_ = json.NewEncoder(mac).Encode([6]string{k.Seat, k.Project, k.ID, protocol, model, hint})
	return hex.EncodeToString(mac.Sum(nil))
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

// Group only similar work. Compare generation options exactly, without
// retaining raw settings or forwarding a client-supplied cache key.
func runnerWorkload(protocol string, fields map[string]json.RawMessage, operation string, size int) scheduler.Workload {
	w := scheduler.Workload{Protocol: protocol, Stream: string(fields["stream"]) == "true", Tools: declaresTools(protocol, fields)}
	switch {
	case size > 64<<10:
		w.Size = 2
	case size > 4<<10:
		w.Size = 1
	}
	if protocol == backend.Gemini {
		w.Stream = strings.HasSuffix(operation, ":streamGenerateContent")
	}
	for _, key := range []string{"reasoning", "output_config", "thinking", "generationConfig", "generation_config"} {
		if raw := fields[key]; len(raw) > 0 {
			h := sha256.New()
			h.Write(w.Options[:])
			h.Write([]byte(key))
			h.Write(raw)
			h.Sum(w.Options[:0])
		}
	}
	return w
}
