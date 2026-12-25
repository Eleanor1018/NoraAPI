package gateway

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

// Only these fields are returned to the console. The URL and secret are
// write-only, including for single-model APIs registered by older clients.
type channelSpec struct {
	ID       string         `json:"id"`
	Seat     string         `json:"seat"`
	Provider string         `json:"provider"`
	Protocol string         `json:"protocol"`
	Capacity int            `json:"capacity"`
	RPM      int            `json:"rpm"`
	Models   []ModelMapping `json:"models"`
	Version  uint64         `json:"version"`
}

type channelCheck struct {
	Model  string    `json:"model"`
	Passed bool      `json:"passed"`
	At     time.Time `json:"at"`
}

type channelView struct {
	channelSpec
	State  string        `json:"state"`
	Check  *channelCheck `json:"check,omitempty"`
	Active int           `json:"active"`
}

func (s *overlay) channel(id string) *binding {
	for i := range s.Backends {
		b := &s.Backends[i]
		if b.ID == id && b.Kind == scheduler.API {
			return b
		}
	}
	return nil
}

// Pre-channel database entries start enabled at revision one. Their first
// edit upgrades them in place without changing the ID or exposing the secret.
func (b binding) revision() uint64 { return max(1, b.Version) }

func (b binding) validChannelState() bool {
	if b.Disabled && (!b.Pending || b.Check != nil) {
		return false
	}
	if b.Check == nil {
		return b.Pending
	}
	return (b.Pending || b.Check.Passed) && !b.Check.At.IsZero() &&
		slices.ContainsFunc(b.mappings(), func(m ModelMapping) bool { return m.Model == b.Check.Model })
}

func (b binding) view() channelView {
	state := "pending"
	switch {
	case !b.Pending:
		state = "enabled"
	case b.Disabled:
		state = "disabled"
	case b.Check != nil && b.Check.Passed:
		state = "verified"
	case b.Check != nil:
		state = "failed"
	}
	return channelView{
		channelSpec: channelSpec{ID: b.ID, Seat: b.Seat, Provider: b.Provider, Protocol: b.Protocol,
			Capacity: b.Capacity, RPM: b.RPM, Models: b.mappings(), Version: b.revision()},
		State: state, Check: b.Check,
	}
}

func (g *Gateway) channelViews(status *scheduler.Status) []channelView {
	managed := make(map[string]channelView)
	for _, b := range g.state.Backends {
		if b.Kind == scheduler.API {
			managed[b.ID] = b.view()
		}
	}
	views := []channelView{}
	for _, workers := range [][]scheduler.Worker{status.Workers, status.Pending} {
		for _, w := range workers {
			if w.Kind != scheduler.API {
				continue
			}
			v, ok := managed[w.ID]
			if !ok {
				// A zero revision denotes read-only deployment inventory.
				v.channelSpec = channelSpec{ID: w.ID, Seat: w.Seat, Provider: w.Provider, Protocol: w.Protocol, Capacity: w.Capacity, RPM: w.RPM}
				v.State = "enabled"
				if w.Pending {
					v.State = "preconfigured"
				}
				for _, model := range w.Models {
					target := g.backends.Target(w.Seat, model, w.ID)
					v.Models = append(v.Models, ModelMapping{Model: model, UpstreamModel: target.UpstreamModel})
				}
			}
			v.Active = w.Active
			views = append(views, v)
		}
	}
	// Only deployment inventory belongs in the legacy activation picker.
	status.Pending = slices.DeleteFunc(status.Pending, func(w scheduler.Worker) bool { return w.Version != 0 })
	return views
}

func (g *Gateway) saveChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		channelSpec
		BaseURL string `json:"base_url"`
		Secret  string `json:"secret"`
	}
	if !decode(w, r, &in) {
		return
	}
	creating := r.Method == http.MethodPost
	if !identifier.MatchString(in.ID) || !identifier.MatchString(in.Provider) || len(in.Models) == 0 ||
		(creating && (in.Version != 0 || in.Secret == "")) || (!creating && in.ID != r.PathValue("id")) {
		reject(w, 400)
		return
	}
	g.mutateChannel(w, r, in.ID, in.Version, creating, func(b *binding) int {
		if !creating {
			if in.Seat != b.Seat {
				return 400
			}
			if in.BaseURL == "" {
				in.BaseURL = b.BaseURL
			}
			if in.Secret == "" {
				// Never redirect a stored credential to a newly supplied URL.
				if in.BaseURL != b.BaseURL || in.Protocol != b.Protocol {
					return 400
				}
				in.Secret = b.Secret
			}
		}
		b.BackendConfig = BackendConfig{ID: in.ID, Seat: in.Seat, Kind: scheduler.API, Provider: in.Provider,
			Protocol: in.Protocol, BaseURL: in.BaseURL, Models: in.Models, Capacity: in.Capacity, RPM: in.RPM, Pending: true}
		b.Secret, b.Check, b.Disabled = in.Secret, nil, false
		return 0
	})
}

func (g *Gateway) setChannelEnabled(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version uint64 `json:"version"`
	}
	if !decode(w, r, &in) {
		return
	}
	enable := r.Pattern == "POST /admin/api/channels/{id}/enable"
	g.mutateChannel(w, r, r.PathValue("id"), in.Version, false, func(b *binding) int {
		if enable {
			if !b.Pending || b.Check == nil || !b.Check.Passed {
				return 409
			}
			b.Pending = false
		} else {
			b.Pending, b.Disabled, b.Check = true, true, nil
		}
		return 0
	})
}

// Mutate the cloned overlay under the existing writer lock. Every transition
// invalidates stale dialogs and delayed verification results. Publish the new
// registry and scheduling policy together only after durable storage succeeds.
func (g *Gateway) mutateChannel(w http.ResponseWriter, r *http.Request, id string, version uint64, creating bool, mutate func(*binding) int) {
	var view channelView
	var conflictModel, conflictID string
	code := g.change(r, func(s *overlay) (func(), int) {
		b := s.channel(id)
		status := 200
		if creating {
			if g.backends.Has(id) {
				return nil, 409
			}
			s.Backends = append(s.Backends, binding{})
			b = &s.Backends[len(s.Backends)-1]
			status = 201
		} else if b == nil {
			return nil, 404
		} else if b.revision() != version {
			return nil, 409
		}
		old, oldURL, wasPending := b.Secret, b.BaseURL, b.Pending
		if code := mutate(b); code != 0 {
			return nil, code
		}
		if !b.validChannelState() {
			return nil, 400
		}
		b.Version = version + 1
		delete(s.Activated, id)
		view = b.view()
		// A trial or state transition changes no connection settings. Keep
		// the exact target held by callers waiting on a compatible replica.
		if !creating && r.Method == http.MethodPost {
			registry := g.backends
			if b.Pending != wasPending {
				registry = registry.Clone()
				conflictModel, conflictID = registry.SetPending(id, b.Pending)
				if conflictID != "" {
					return nil, 409
				}
			}
			return func() {
				g.backends = registry
				view.Active = g.pool.SetAPIState(id, b.Version, b.Pending)
				// A completed trial holds its own slot until this handler exits.
				if b.Pending && b.Check != nil {
					view.Active--
				}
			}, status
		}
		if g.clients[b.Seat] == nil {
			return nil, 404
		}
		digest := auth.Key(b.Secret)
		if old != b.Secret && g.used[digest] {
			return nil, 409
		}
		draft := &Gateway{backends: g.backends.Clone()}
		draft.backends.Remove(id)
		spec, err := draft.register(*b)
		if err != nil {
			return nil, 400
		}
		spec.Version = b.Version
		return func() {
			g.backends = draft.backends
			if old != "" {
				delete(g.used, auth.Key(old))
			}
			g.used[digest] = true
			if creating {
				g.pool.Extend(nil, []scheduler.Worker{spec})
			} else {
				newConnection := old != b.Secret || strings.TrimSuffix(oldURL, "/") != strings.TrimSuffix(b.BaseURL, "/")
				view.Active = g.pool.ReplaceAPI(spec, newConnection)
			}
		}, status
	})
	if conflictID != "" {
		respond(w, code, map[string]any{"error": map[string]string{
			"code": "channel_model_conflict", "model": conflictModel, "channel_id": conflictID,
			"message": "公开模型 " + conflictModel + " 与渠道 " + conflictID + " 的提供方或协议不一致",
		}})
		return
	}
	if code != 200 && code != 201 {
		reject(w, code)
		return
	}
	respond(w, code, view)
}
