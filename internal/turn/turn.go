// Package turn is the narrow boundary between wire protocols and CLI workers.
// Each request includes its own history. A worker never needs a client key.
package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

// Request carries a complete Responses conversation, normalized to input items.
// Input may include configuration_update and additional_tools from Codex.
type Request struct {
	// Scope is an opaque, gateway-issued hint for a single authorized conversation.
	// It never comes from a client body and is not an authorization credential.
	Scope        string            `json:"scope,omitempty"`
	Model        string            `json:"model"`
	Instructions string            `json:"instructions,omitempty"`
	Input        []json.RawMessage `json:"input"`
	Tools        []json.RawMessage `json:"tools,omitempty"`
	ToolChoice   string            `json:"tool_choice,omitempty"`
	Effort       string            `json:"effort,omitempty"`
}

// TextMessage gives top-level string prompts and their later history entries
// the same wire representation, including escaping and field order.
func TextMessage(role, text string) json.RawMessage {
	kind := "input_text"
	if role == "assistant" {
		kind = "output_text"
	}
	type part struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type message struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []part `json:"content"`
	}
	raw, _ := json.Marshal(message{"message", role, []part{{kind, text}}})
	return raw
}

// Event is a text delta, a terminal client-side function request, a usage
// snapshot or a keepalive. An error-free return from Execute signals completion.
type Event struct {
	KeepAlive bool             `json:"keep_alive,omitempty"`
	Delta     string           `json:"delta,omitempty"`
	Call      *Call            `json:"call,omitempty"`
	Usage     *telemetry.Usage `json:"usage,omitempty"`
}

type Call struct {
	Namespace string `json:"namespace,omitempty"`
	Custom    bool   `json:"custom,omitempty"`
	ID        string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Emit func(Event) error

// Execute must stop when ctx is canceled or emit fails. Session is an
// affinity hint, never an identity or permission. Empty disables affinity.
type Execute func(ctx context.Context, session string, req Request, emit Emit) error

type pathKey struct{}

// WithPath attaches an optional diagnostics sink for a single synchronous Run.
// It is local to this process and never part of a request or public event.
func WithPath(ctx context.Context, path *telemetry.RunnerPath) context.Context {
	return context.WithValue(ctx, pathKey{}, path)
}

func Path(ctx context.Context) *telemetry.RunnerPath {
	path, _ := ctx.Value(pathKey{}).(*telemetry.RunnerPath)
	return path
}

var (
	ErrInvalid     = errors.New("unsupported or malformed input")
	ErrBusy        = errors.New("worker capacity exceeded")
	ErrUnavailable = errors.New("no available worker")
	ErrModel       = errors.New("model not available")
)

// ErrToolBlocked marks a prohibited tool event from a text-only Runner.
// It is never evidence of a quota, login or model permission failure.
var ErrToolBlocked = fmt.Errorf("runner tool blocked: %w", ErrUnavailable)

// ErrModelDenied is definitive evidence about one Runner model. It never
// implies a login failure, shared quota exhaustion or a malformed client request.
var ErrModelDenied = fmt.Errorf("model denied by provider: %w", ErrUnavailable)

// ErrQuota pauses all replicas for a seat until explicit operator recovery.
var ErrQuota = errors.New("seat quota exhausted")

// AffectsAdmission reports provider evidence that must reach the scheduler
// even when the client disconnects as the terminal frame arrives.
func AffectsAdmission(err error) bool {
	return errors.Is(err, ErrQuota) || errors.Is(err, ErrModelDenied)
}

// ErrLocalInvalid identifies an adapter rejection before a Runner call.
// It must not count as a dispatch or establish a session binding.
var ErrLocalInvalid = fmt.Errorf("local request validation: %w", ErrInvalid)

// ErrUpstreamInvalid marks a direct vendor 400/422 rejection while matching
// ErrInvalid for callers preserving public invalid-request responses.
var ErrUpstreamInvalid = fmt.Errorf("upstream invalid request: %w", ErrInvalid)

// RateLimit carries a vendor cooldown without exposing private HTTP headers.
type RateLimit struct{ After time.Duration }

func (e *RateLimit) Error() string { return ErrBusy.Error() }
func (e *RateLimit) Unwrap() error { return ErrBusy }
