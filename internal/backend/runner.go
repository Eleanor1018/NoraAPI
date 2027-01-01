package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/bridge"
	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type scopeKey struct{}
type callKey struct{}

// WithRunnerCall records a handoff only for this dispatch. The scheduler
// binds the opaque ID to the originating instance, never to a log record.
func WithRunnerCall(r *http.Request, id *string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), callKey{}, id))
}

// WithRunnerScope binds the gateway decision to this request only.
func WithRunnerScope(r *http.Request, scope string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), scopeKey{}, scope))
}

// Validate the advertised inventory before dispatch. Schema and CLI policy
// validation stay with the Runner that installs the functions.
func agyFunctions(tools []json.RawMessage) ([]string, error) {
	if len(tools) > turn.MaxAgyTools {
		return nil, turn.ErrLocalInvalid
	}
	names := make([]string, 0, len(tools))
	for _, raw := range tools {
		var tool struct{ Type, Name string }
		if json.Unmarshal(raw, &tool) != nil || tool.Type != "function" || tool.Name == "" || slices.Contains(names, tool.Name) {
			return nil, turn.ErrLocalInvalid
		}
		names = append(names, tool.Name)
	}
	return names, nil
}

// Runner applies CLI-specific validation and event translation only on
// this path. Responses sent by native APIs never pass through turn.Event.
func Runner(client worker.Client) Endpoint {
	codex := client.Provider == "codex" || client.Provider == ""
	return Endpoint{Probe: client.Probe, CheckModel: client.CheckModel, Execute: func(w http.ResponseWriter, r *http.Request, body []byte, rec *telemetry.Record) error {
		claude := client.ClaudeSDK && client.Provider == "claude" && rec.Protocol == Anthropic
		agy := client.AntigravityMCP && client.Provider == "antigravity" && rec.Protocol == Responses
		run := func(ctx context.Context, _ string, req turn.Request, emit turn.Emit) error {
			req.Scope, _ = r.Context().Value(scopeKey{}).(string)
			var functions []string
			if !codex && len(req.Tools) != 0 {
				switch {
				case req.Scope == "" || req.Effort != "" || req.ToolChoice == "none":
					return turn.ErrLocalInvalid
				case agy:
					var err error
					if functions, err = agyFunctions(req.Tools); err != nil {
						return err
					}
				case !claude || len(req.Tools) != 1:
					return turn.ErrLocalInvalid
				}
			}
			var path *telemetry.RunnerPath
			if codex {
				path = new(telemetry.RunnerPath)
				ctx = turn.WithPath(ctx, path)
				ms := time.Since(rec.StartedAt).Milliseconds()
				rec.DispatchMS = &ms
			}
			var hasOutput bool
			err := client.Run(ctx, req, func(event turn.Event) error {
				if c := event.Call; c != nil {
					if !codex && len(req.Tools) == 0 {
						return turn.ErrToolBlocked
					}
					if agy && (hasOutput || c.Custom || c.Namespace != "" || !slices.Contains(functions, c.Name)) {
						return turn.ErrToolBlocked
					}
					if id, _ := r.Context().Value(callKey{}).(*string); id != nil {
						*id = c.ID
					}
				}
				if event.Usage != nil {
					rec.Usage = *event.Usage
					if rec.Protocol == Responses {
						return nil
					}
				}
				if event.Delta != "" || event.Call != nil {
					hasOutput = true
					rec.MarkContent()
				}
				return emit(event)
			})
			if path != nil && path.Mode != "" {
				rec.RunnerPath = path
			}
			// A clean Runner end frame proves delivery of the CLI result,
			// not that the CLI produced an answer. Never replay the turn.
			if codex && err == nil && !hasOutput {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				rec.Reason = "empty_output"
				rec.EmptyCause = path.EmptyCause
				if rec.Protocol == Responses {
					return responses.ErrNoOutput
				}
			}
			return err
		}
		if rec.Protocol == Gemini || rec.Protocol == Anthropic {
			return nativeTurn(w, r, body, rec, run, client.Identity)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		result := turn.ErrLocalInvalid
		responses.New(func(ctx context.Context, session string, req turn.Request, emit turn.Emit) error {
			result = run(ctx, session, req, emit)
			if result == nil {
				// The runner sent its end frame. A later downstream write
				// failure is a transport result, not a new model outcome.
				rec.Outcome = telemetry.Completed
			} else if ctx.Err() != nil && !turn.AffectsAdmission(result) {
				result = ctx.Err()
			}
			if errors.Is(result, turn.ErrQuota) {
				return turn.ErrBusy
			}
			return result
		}).ServeHTTP(w, r)
		return result
	}}
}

// The caller has already authorized the public model and reserved the
// selected Runner. Neither the request body nor a codec can override it.
func nativeTurn(w http.ResponseWriter, r *http.Request, body []byte, rec *telemetry.Record, run turn.Execute, identity worker.Identity) error {
	stream := &bridge.Stream{Writer: w}
	var req turn.Request
	textOnly := identity.Provider != "codex" && identity.Provider != ""
	var codec bridge.Encoder
	var err error
	switch rec.Protocol {
	case Anthropic:
		var streaming bool
		decode := bridge.DecodeAnthropic
		if identity.ClaudeSDK {
			decode = bridge.DecodeClaudeSDK
		} else if textOnly {
			decode = bridge.DecodeAnthropicText
		}
		req, streaming, err = decode(body, rec.Model)
		codec = bridge.NewAnthropic(stream, rec.Model, streaming)
	case Gemini:
		decode := bridge.DecodeGemini
		if textOnly {
			decode = bridge.DecodeGeminiText
		}
		req, err = decode(body, rec.Model)
		codec = bridge.NewGemini(stream, rec.Model, strings.HasSuffix(r.PathValue("operation"), ":streamGenerateContent"))
	default:
		return turn.ErrModel
	}
	if errors.Is(err, turn.ErrInvalid) {
		return turn.ErrLocalInvalid
	}
	if err != nil {
		return err
	}
	if err = bridge.Relay(r.Context(), stream, codec, req, run); err != nil {
		return err
	}
	rec.Outcome = telemetry.Completed
	return nil
}
