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

// A public model on a seat has exactly one protocol and billing path.
// Multiple replicas must agree on the provider and the physical model.
type Route struct {
	Kind, Protocol, Provider, UpstreamModel, AuthMode string
}

type key struct{ seat, model string }

// Execute owns the response once it starts writing. Before that point
// the gateway can still translate errors into the client's protocol.
type Execute func(http.ResponseWriter, *http.Request, []byte, *telemetry.Record) error

type Probe func(context.Context) (*account.Snapshot, bool)

type Endpoint struct {
	Execute Execute
	Probe   Probe // nil for APIs without a non-billable probe
}

type Registry struct {
	routes    map[key]Route
	endpoints map[string]Endpoint
}

func NewRegistry() *Registry {
	return &Registry{routes: make(map[key]Route), endpoints: make(map[string]Endpoint)}
}

// Clone makes a staging registry. Only publish it after the control write commits.
func (r *Registry) Clone() *Registry {
	return &Registry{routes: maps.Clone(r.routes), endpoints: maps.Clone(r.endpoints)}
}

// Register is called on an unpublished registry.
func (r *Registry) Register(id, seat, model string, route Route, endpoint Endpoint) error {
	if _, ok := r.endpoints[id]; ok || endpoint.Execute == nil {
		return errors.New("duplicate or invalid backend")
	}
	k := key{seat, model}
	if prior, ok := r.routes[k]; ok && prior != route {
		return errors.New("ambiguous backend route: use distinct public model names")
	}
	r.routes[k], r.endpoints[id] = route, endpoint
	return nil
}

func (r *Registry) Resolve(seat, model string) (Route, bool) {
	route, ok := r.routes[key{seat, model}]
	return route, ok
}

func (r *Registry) Endpoint(id string) Endpoint { return r.endpoints[id] }

func (r *Registry) Probes() map[string]Probe {
	probes := make(map[string]Probe)
	for id, e := range r.endpoints {
		if e.Probe != nil {
			probes[id] = e.Probe
		}
	}
	return probes
}
