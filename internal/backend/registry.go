// Package backend binds public routes to immutable execution adapters.
// Only the scheduler holds mutable availability and load.
package backend

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

const (
	Anthropic = "anthropic"
	Gemini    = "gemini"
	Responses = "responses"
	Chat      = "chat_completions"
)

// A public model on a seat has exactly one upstream protocol and billing path.
// API replicas may have different vendor names for that public model.
type Route struct {
	AntigravityMCP                                    bool
	ClaudeSDK                                         bool
	Kind, Protocol, Provider, UpstreamModel, AuthMode string
}

type key struct{ seat, model string }

// Execute owns the response once it starts writing. Before that point
// the gateway can still translate errors into the client's protocol.
type Execute func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error

type Probe func(context.Context) (*account.Snapshot, bool)

type Endpoint struct {
	CheckModel func(context.Context, string) error // Explicit subscription trial only.
	Execute    Execute
	Probe      Probe // nil for APIs without a non-billable probe
}

// Targets are immutable. Dispatch can hold a target across a registry swap.
type Target struct {
	Route
	Endpoint
}

type Registry struct {
	routes  map[key]map[string]*Target
	pending map[string]bool // Managed API drafts are reachable only by explicit trials.
	probes  map[string]Probe
}

func NewRegistry() *Registry {
	return &Registry{routes: make(map[key]map[string]*Target), probes: make(map[string]Probe), pending: make(map[string]bool)}
}

// Clone makes a staging registry. Only publish it after the control write commits.
func (r *Registry) Clone() *Registry {
	return &Registry{routes: maps.Clone(r.routes), probes: maps.Clone(r.probes), pending: maps.Clone(r.pending)}
}

// Register is called on an unpublished registry.
func (r *Registry) Register(id, seat, model string, route Route, endpoint Endpoint) error {
	return r.RegisterModels(id, seat, map[string]Target{model: {route, endpoint}}, false)
}

// Only the changed model indexes are copied from the previous registry.
func (r *Registry) RegisterModels(id, seat string, targets map[string]Target, pending bool) error {
	if r.Has(id) || len(targets) == 0 {
		return errors.New("duplicate or invalid backend")
	}
	for model, target := range targets {
		if target.Execute == nil {
			return errors.New("invalid backend")
		}
		if r.conflict(key{seat, model}, target, pending) != "" {
			return errors.New("ambiguous backend route: use distinct public model names")
		}
	}
	if pending {
		r.pending[id] = true
	}
	for model, target := range targets {
		k := key{seat, model}
		index := maps.Clone(r.routes[k])
		if index == nil {
			index = make(map[string]*Target)
		}
		index[id] = &target
		r.routes[k], r.probes[id] = index, target.Probe
	}
	return nil
}

// Drafts do not reserve public aliases. Activation checks the protocol and
// billing boundary against every published replica, regardless of load order.
func (r *Registry) conflict(k key, target Target, pending bool) string {
	if pending {
		return ""
	}
	for id, prior := range r.routes[k] {
		if r.pending[id] {
			continue
		}
		if prior.policy() != target.policy() {
			return id
		}
	}
	return ""
}

// SetPending checks all aliases before publishing any of them. It leaves the
// immutable adapters intact and reports only public identifiers on conflict.
func (r *Registry) SetPending(id string, pending bool) (model, peer string) {
	if pending {
		r.pending[id] = true
		return "", ""
	}
	for k, targets := range r.routes {
		if t := targets[id]; t != nil {
			if other := r.conflict(k, *t, false); other != "" {
				return k.model, other
			}
		}
	}
	delete(r.pending, id)
	return "", ""
}

func (r *Registry) Remove(id string) {
	delete(r.pending, id)
	delete(r.probes, id)
	for k, targets := range r.routes {
		if targets[id] == nil {
			continue
		}
		if len(targets) == 1 {
			delete(r.routes, k)
		} else {
			r.routes[k] = maps.Clone(targets)
			delete(r.routes[k], id)
		}
	}
}

func (route Route) policy() Route {
	// Tool handoff is an instance capability, not a route-wide grant.
	// Keep the actual flags on each immutable Target for the lease recheck.
	route.ClaudeSDK, route.AntigravityMCP = false, false
	if route.Kind == "api" {
		route.UpstreamModel = ""
	}
	return route
}

// Resolve identifies the common routing policy. Select the actual upstream
// model only after the scheduler has leased a specific backend.
func (r *Registry) Resolve(seat, model string) (Route, bool) {
	for id, target := range r.routes[key{seat, model}] {
		if !r.pending[id] {
			return target.policy(), true
		}
	}
	return Route{}, false
}

func (r *Registry) Target(seat, model, id string) *Target {
	return r.routes[key{seat, model}][id]
}

// PublishedTarget rechecks the selected replica against the public policy
// resolved before admission. Trials may access unpublished targets via Target.
func (r *Registry) PublishedTarget(seat, model, id string, policy Route) *Target {
	t := r.Target(seat, model, id)
	if t == nil || r.pending[id] || t.policy() != policy {
		return nil
	}
	return t
}

func (r *Registry) Has(id string) bool {
	_, ok := r.probes[id]
	return ok
}

func (r *Registry) Probe(id string) Probe { return r.probes[id] }

func (r *Registry) Probes() map[string]Probe {
	probes := make(map[string]Probe)
	for id, probe := range r.probes {
		if probe != nil {
			probes[id] = probe
		}
	}
	return probes
}

// Accepts describes request formats, not a change of upstream or billing.
// Only subscription Runners add native ingress to their Responses route.
func (route Route) Accepts(protocol string) bool {
	if route.Protocol == protocol {
		return true
	}
	if route.Kind != "runner" || route.Protocol != Responses || account.Mode(route.Provider, route.AuthMode) != account.Subscription {
		return false
	}
	switch route.Provider {
	case "codex":
		return protocol == Anthropic || protocol == Gemini
	case "claude":
		return protocol == Anthropic
	case "gemini", "antigravity":
		return protocol == Gemini
	}
	return false
}
