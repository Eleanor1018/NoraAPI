package gateway

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

func (g *Gateway) createBackend(w http.ResponseWriter, r *http.Request) {
	var input struct {
		BackendConfig
		Secret string `json:"secret"`
	}
	if !decode(w, r, &input) {
		return
	}
	b := binding{BackendConfig: input.BackendConfig, Secret: input.Secret}
	// A browser can supply a new credential but can never select an
	// environment variable from the gateway process.
	if b.SecretEnv != "" || b.Pending || len(b.Models) != 0 || !identifier.MatchString(b.ID) || !identifier.MatchString(b.Model) ||
		!identifier.MatchString(b.Provider) || len(b.Secret) == 0 || strings.ContainsAny(b.Secret, " \t\r\n") ||
		(b.Kind == scheduler.Runner && len(b.Secret) < 32) {
		reject(w, 400)
		return
	}
	digest := auth.Key(b.Secret)
	code := g.change(r, func(s *overlay) (func(), int) {
		if g.clients[b.Seat] == nil {
			return nil, 404
		}
		if g.used[digest] || g.backends.Endpoint(b.ID).Execute != nil {
			return nil, 409
		}
		// Build a detached registry first. Failed validation or storage writes
		// must never start a probe or make a new secret available to a route.
		draft := &Gateway{backends: g.backends.Clone(), reverse: maps.Clone(g.reverse)}
		spec, err := draft.register(b.BackendConfig, b.Secret)
		if err != nil {
			return nil, 400
		}
		s.Backends = append(s.Backends, b)
		return func() {
			g.backends, g.reverse = draft.backends, draft.reverse
			g.used[digest] = true
			g.pool.Extend(nil, []scheduler.Worker{spec})
			if probe := g.backends.Endpoint(b.ID).Probe; probe != nil && g.monitor != nil {
				g.watch(g.monitor, b.ID, probe)
			}
		}, 201
	})
	if code != 201 {
		reject(w, code)
		return
	}
	respond(w, code, map[string]string{"id": b.ID})
}

func (g *Gateway) operatorAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var drain struct {
		Draining *bool `json:"draining"`
	}
	if r.Method == http.MethodPut {
		if !decode(w, r, &drain) {
			return
		}
		if drain.Draining == nil {
			reject(w, 400)
			return
		}
	}
	code := g.change(r, func(s *overlay) (func(), int) {
		switch {
		case drain.Draining != nil:
			if !g.pool.Enabled(id) {
				return nil, 404
			}
			if *drain.Draining {
				s.Draining[id] = true
			} else {
				delete(s.Draining, id)
			}
			return func() { g.pool.Drain(id, *drain.Draining) }, 204
		case r.Pattern == "POST /admin/api/seats/{id}/resume":
			if g.clients[id] == nil {
				return nil, 404
			}
			query, err := url.ParseQuery(r.URL.RawQuery)
			provider := query.Get("provider")
			if err != nil || (len(query) != 0 && (len(query) != 1 || len(query["provider"]) != 1 || account.Mode(provider, account.Subscription) == "")) {
				return nil, 400
			}
			if provider == "" {
				delete(s.PausedProviders, id)
			} else {
				kept := slices.DeleteFunc(slices.Clone(s.PausedProviders[id]), func(p string) bool { return p == provider })
				if len(kept) == 0 {
					delete(s.PausedProviders, id)
				} else {
					s.PausedProviders[id] = kept
				}
			}
			return func() { g.pool.SetPaused(id, provider, false) }, 204
		default:
			if g.backends.Endpoint(id).Execute == nil {
				return nil, 404
			}
			if g.pool.Enabled(id) {
				return nil, 204
			}
			if s.channel(id) != nil {
				return nil, 409
			}
			s.Activated[id] = true
			return func() { g.pool.Activate(id) }, 204
		}
	})
	if code != 204 {
		reject(w, code)
		return
	}
	w.WriteHeader(204)
}

func (g *Gateway) persistPause(seat string) error {
	if g.db == nil {
		return nil
	}
	g.writer.Lock()
	defer g.writer.Unlock()
	providers := g.pool.PausedProviders(seat)
	if slices.Equal(g.state.PausedProviders[seat], providers) {
		return nil
	}
	next := g.state.clone()
	next.PausedProviders[seat] = providers
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return g.commit(ctx, next, func() {})
}
