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
// API replicas may have different vendor names for that public model.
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

// Targets are immutable. Dispatch can hold a target across a registry swap.
type Target struct {
	Route
	Endpoint
}

type Registry struct {
	routes map[key]map[string]*Target
	probes map[string]Probe
	trials map[string]map[string]*Target
}

func NewRegistry() *Registry {
	return &Registry{routes: make(map[key]map[string]*Target), probes: make(map[string]Probe), trials: make(map[string]map[string]*Target)}
}

// Clone makes a staging registry. Only publish it after the control write commits.
func (r *Registry) Clone() *Registry {
	return &Registry{routes: maps.Clone(r.routes), probes: maps.Clone(r.probes), trials: maps.Clone(r.trials)}
}

// Register is called on an unpublished registry.
func (r *Registry) Register(id, seat, model string, route Route, endpoint Endpoint) error {
	return r.RegisterModels(id, seat, map[string]Target{model: {route, endpoint}})
}

// Only the changed model indexes are copied from the previous registry.
func (r *Registry) RegisterModels(id, seat string, targets map[string]Target) error {
	if r.Has(id) || len(targets) == 0 {
		return errors.New("duplicate or invalid backend")
	}
	for model, target := range targets {
		if target.Execute == nil {
			return errors.New("invalid backend")
		}
		if prior, ok := r.Resolve(seat, model); ok && prior != target.policy() {
			return errors.New("ambiguous backend route: use distinct public model names")
		}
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

// Stage keeps draft endpoints available only for explicit channel trials.
// A staged alias never participates in public routing or replica selection.
func (r *Registry) Stage(id string, targets map[string]Target) error {
	if r.Has(id) || len(targets) == 0 {
		return errors.New("duplicate or invalid channel")
	}
	trials := make(map[string]*Target, len(targets))
	for model, target := range targets {
		if target.Execute == nil {
			return errors.New("invalid trial endpoint")
		}
		trials[model] = &target
	}
	r.trials[id] = trials
	return nil
}

func (r *Registry) Trial(id, model string) *Target {
	return r.trials[id][model]
}

func (r *Registry) Remove(id string) {
	delete(r.trials, id)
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
	if route.Kind == "api" {
		route.UpstreamModel = ""
	}
	return route
}

// Resolve identifies the common routing policy. Select the actual upstream
// model only after the scheduler has leased a specific backend.
func (r *Registry) Resolve(seat, model string) (Route, bool) {
	for _, target := range r.routes[key{seat, model}] {
		return target.policy(), true
	}
	return Route{}, false
}

func (r *Registry) Target(seat, model, id string) *Target {
	return r.routes[key{seat, model}][id]
}

func (r *Registry) Has(id string) bool {
	_, ok := r.probes[id]
	return ok || r.trials[id] != nil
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
