package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"golang.org/x/time/rate"
)

type keyPolicy struct {
	MaxConcurrency int        `json:"max_concurrency,omitempty"`
	RPM            int        `json:"rpm,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	Models         []string   `json:"models,omitempty"`
}

type policyInput struct {
	MaxConcurrency *int     `json:"max_concurrency"`
	RPM            *int     `json:"rpm"`
	ExpiresAt      *string  `json:"expires_at"`
	Models         []string `json:"models"`
	AllModels      bool     `json:"all_models"`
}

func (p keyPolicy) expired(now time.Time) bool {
	return p.ExpiresAt != nil && !now.Before(*p.ExpiresAt)
}

func (p keyPolicy) allows(model string) bool {
	if p.Models == nil {
		return true
	}
	_, ok := slices.BinarySearch(p.Models, model)
	return ok
}

// Policies name public models only. Withdrawn models stay on a stored
// allowlist so restoring state can never implicitly grant seat-wide access.
func (p keyPolicy) valid() bool {
	if p.MaxConcurrency < 0 || p.MaxConcurrency > 65536 || p.RPM < 0 || p.RPM > 10000000 {
		return false
	}
	if p.Models != nil && len(p.Models) == 0 {
		return false
	}
	for i, m := range p.Models {
		if !identifier.MatchString(m) || (i > 0 && m <= p.Models[i-1]) {
			return false
		}
	}
	return true
}

func (g *Gateway) applyPolicy(k *keyInfo, input policyInput) bool {
	if input.MaxConcurrency != nil {
		k.MaxConcurrency = *input.MaxConcurrency
	}
	if input.RPM != nil {
		k.RPM = *input.RPM
	}
	if input.ExpiresAt != nil {
		k.ExpiresAt = nil
		if *input.ExpiresAt != "" {
			expiry, ok := timeBound([]string{*input.ExpiresAt})
			if !ok || !expiry.After(time.Now()) {
				return false
			}
			k.ExpiresAt = &expiry
		}
	}
	if input.AllModels {
		k.Models = nil
	}
	if input.Models != nil {
		if input.AllModels {
			return false
		}
		published := g.pool.Models(k.Seat)
		for _, model := range input.Models {
			// Only an explicit grant may survive withdrawal. A seat-wide
			// key has no stored names to carry over into a new allowlist.
			if _, retained := slices.BinarySearch(k.Models, model); retained {
				continue
			}
			if _, ok := slices.BinarySearch(published, model); !ok {
				return false
			}
		}
		k.Models = slices.Clone(input.Models)
		slices.Sort(k.Models)
	}
	return k.valid()
}

// The caller holds g.mu. Only non-revoked credentials have a runtime entry.
func (g *Gateway) authorize(digest auth.Digest, model string) (*accessKey, string) {
	k := g.keys[digest]
	if k == nil {
		return nil, "key_revoked"
	}
	if k.expired(time.Now()) {
		return nil, "key_expired"
	}
	if k.Project != "" && g.state.Projects[k.Project].Paused {
		return nil, "project_paused"
	}
	if model != "" && !k.allows(model) {
		return nil, "model_unavailable"
	}
	return k, ""
}

func (k *accessKey) session(hint string) string {
	if hint == "" || k.Project == "" {
		return hint
	}
	// SessionHint rejects control characters. A legacy hint cannot collide
	// with a project namespace. Empty hints must remain unserialized.
	return k.Project + "\x00" + hint
}

func (g *Gateway) visibleModels(digest auth.Digest, protocol string) ([]string, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	k, _ := g.authorize(digest, "")
	if k == nil {
		return nil, false
	}
	var visible []string
	for _, m := range g.pool.Models(k.Seat) {
		route, ok := g.backends.Resolve(k.Seat, m)
		if ok && k.allows(m) && (protocol == "" || route.Accepts(protocol)) {
			visible = append(visible, m)
		}
	}
	return visible, true
}

// Admission and dispatch both require a published route for this protocol.
// At dispatch also verify that the selected endpoint still serves that route.
func (g *Gateway) resolveKey(digest auth.Digest, model, protocol, id string) (*accessKey, backend.Route, string) {
	k, reason := g.authorize(digest, model)
	if k == nil {
		return nil, backend.Route{}, reason
	}
	route, ok := g.backends.Resolve(k.Seat, model)
	if !ok || !route.Accepts(protocol) || !g.pool.Publishes(k.Seat, model, id) {
		return nil, backend.Route{}, "model_unavailable"
	}
	return k, route, ""
}

// Counters live only in this process. g.mu serializes reservations with
// policy updates. Releasing an in-flight request never resurrects a revoked key.
type accessKey struct {
	keyInfo // immutable, including while the request waits for a worker
	*keyBudget
}

func newAccessKey(info keyInfo) *accessKey {
	return &accessKey{keyInfo: info, keyBudget: new(keyBudget)}
}

type keyBudget struct {
	active  int
	limiter *rate.Limiter
}

// Keep the immutable routing snapshot with the key reservation. A queued
// request must not inherit a replacement channel's upstream or credentials.
type admission struct {
	require  scheduler.Capability
	key      *accessKey
	route    backend.Route
	registry *backend.Registry
}

// Responses allows empty or null tool inventories. Leave tool_choice
// validation to the Responses decoder, including explicit auto and none.
func declaresTools(protocol string, fields map[string]json.RawMessage) bool {
	if protocol == backend.Responses {
		raw := fields["tools"]
		return len(raw) > 0 && string(raw) != "null" && !(raw[0] == '[' && bytes.Equal(bytes.TrimSpace(raw[1:]), []byte("]")))
	}
	for _, key := range []string{"tools", "tool_choice", "toolConfig", "tool_config", "mcp_servers"} {
		if fields[key] != nil {
			return true
		}
	}
	return false
}

func (g *Gateway) admit(digest auth.Digest, model, protocol string, fields map[string]json.RawMessage, countOnly bool) (admission, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	k, route, reason := g.resolveKey(digest, model, protocol, "")
	if reason != "" {
		return admission{}, reason
	}
	// Only a direct API can count tokens. Reject capability probes before
	// reserving concurrency or consuming the key's rate budget.
	if countOnly && route.Kind != scheduler.API {
		return admission{}, "model_unavailable"
	}
	if route.Kind == scheduler.API && !foreground(fields, protocol) {
		return admission{}, "invalid_request"
	}
	// The Runner decoders accept case-insensitive struct keys. Do not let a
	// second spelling bypass a tool requirement or change the reply ID.
	if route.Kind == scheduler.Runner {
		for k := range fields {
			for _, canonical := range []string{"tools", "input", "messages", "stream", "contents"} {
				if k != canonical && strings.EqualFold(k, canonical) {
					return admission{route: route}, "invalid_request"
				}
			}
		}
	}
	// A text-only route cannot honor a client tool declaration. Reject it
	// before charging the key or binding a conversation to a Runner.
	var require scheduler.Capability
	if route.Kind == scheduler.Runner && route.Provider != "codex" && route.Provider != "" && declaresTools(protocol, fields) {
		switch {
		case route.Provider == "claude" && protocol == backend.Anthropic:
			require = scheduler.ClaudeSDK
		case route.Provider == "antigravity" && protocol == backend.Responses && string(fields["stream"]) == "true":
			require = scheduler.AntigravityMCP
		default:
			return admission{route: route}, "client_tools_unsupported"
		}
		if !g.pool.Supports(k.Seat, model, require) {
			return admission{route: route}, "client_tools_unsupported"
		}
	}
	if k.MaxConcurrency > 0 && k.active >= k.MaxConcurrency {
		return admission{}, "key_concurrency"
	}
	if k.RPM > 0 {
		if k.limiter == nil {
			k.limiter = rate.NewLimiter(rate.Limit(k.RPM)/60, k.RPM)
		}
		if !k.limiter.Allow() {
			return admission{}, "key_rate_limited"
		}
	}
	k.active++
	return admission{key: k, route: route, registry: g.backends, require: require}, ""
}

func (g *Gateway) dispatchTarget(a admission, digest auth.Digest, model, protocol, id string) (*backend.Target, string) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	live, route, reason := g.resolveKey(digest, model, protocol, id)
	if reason != "" {
		return nil, reason
	}
	target := g.backends.PublishedTarget(live.Seat, model, id, a.route)
	// Newly published replicas may take queued work under the same policy.
	// A replacement for an existing target cannot inherit an old reservation.
	prior := a.registry.Target(a.key.Seat, model, id)
	if target == nil || route != a.route || (prior != nil && prior != target) {
		return nil, "model_unavailable"
	}
	if a.require == scheduler.ClaudeSDK && !target.ClaudeSDK || a.require == scheduler.AntigravityMCP && !target.AntigravityMCP {
		return nil, "client_tools_unsupported"
	}
	return target, a.key.recheck(live)
}

func (g *Gateway) releaseKey(k *accessKey) {
	g.mu.Lock()
	k.active--
	if k.active == 0 {
		delete(g.revokedLeases, k.ID)
	}
	g.mu.Unlock()
}

// A lease acquired under a looser limit cannot be dispatched after an
// operator tightens that limit. Never charge the same request a second time.
func (k *accessKey) recheck(current *accessKey) string {
	if current.MaxConcurrency > 0 && (k.MaxConcurrency == 0 || current.MaxConcurrency < k.MaxConcurrency) {
		return "key_concurrency"
	}
	if current.RPM > 0 && (k.RPM == 0 || current.RPM < k.RPM) {
		return "key_rate_limited"
	}
	return ""
}

func (w *responseWriter) deny(r *http.Request, reason string) {
	// A scheduler reservation rejected at the last check never reached a backend.
	w.record.Backend, w.record.Affinity = "", false
	w.record.Reason = reason
	switch reason {
	case "key_concurrency", "key_rate_limited":
		protocolError(w, r, turn.ErrBusy)
	case "invalid_request", "client_tools_unsupported":
		protocolError(w, r, turn.ErrInvalid)
	case "model_unavailable":
		protocolError(w, r, turn.ErrModel)
	default:
		publicError(w, r, http.StatusUnauthorized)
	}
}

// Updates cannot move a credential or bring an expired/revoked one back.
// Keep active leases and the remaining balance of a running token bucket.
func (g *Gateway) updatePolicy(w http.ResponseWriter, r *http.Request) {
	var input policyInput
	if !decode(w, r, &input) {
		return
	}
	if input.ExpiresAt == nil && input.MaxConcurrency == nil && input.RPM == nil && input.Models == nil && !input.AllModels {
		reject(w, 400)
		return
	}
	code := g.change(r, func(s *overlay) (func(), int) {
		for i := range s.Keys {
			key := &s.Keys[i]
			if key.ID != r.PathValue("id") {
				continue
			}
			if key.Revoked || key.expired(time.Now()) {
				return nil, 409
			}
			if !g.applyPolicy(&key.keyInfo, input) {
				return nil, 400
			}
			return func() {
				k := g.keys[key.Digest]
				if key.RPM == 0 {
					k.limiter = nil
				} else if k.limiter != nil && k.RPM != key.RPM {
					k.limiter.SetLimit(rate.Limit(key.RPM) / 60)
					k.limiter.SetBurst(key.RPM)
				}
				g.keys[key.Digest] = &accessKey{keyInfo: key.keyInfo, keyBudget: k.keyBudget}
			}, 204
		}
		return nil, 404
	})
	if code != 204 {
		reject(w, code)
		return
	}
	w.WriteHeader(code)
}
