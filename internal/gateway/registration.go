package gateway

import (
	"crypto/rand"
	"maps"
	"net/http"
	"slices"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
)

func (b binding) subscription() bool {
	return b.Kind == scheduler.Runner && account.Mode(b.Provider, b.AuthMode) == account.Subscription
}

// Persist the high watermark even after retirement so an old operator tab
// cannot mutate a different instance subsequently registered under this ID.
func (s *overlay) nextRegistration() uint64 {
	s.RegistrationSeq++
	return s.RegistrationSeq
}

type registrationChange struct {
	AntigravityMCP *bool    `json:"antigravity_mcp"`
	Revision       uint64   `json:"revision"`
	Models         []string `json:"models"`
	Rotate         bool     `json:"rotate_token"`
}

func (g *Gateway) changeRegistration(w http.ResponseWriter, r *http.Request) {
	var in registrationChange
	if !decode(w, r, &in) {
		return
	}
	remove := r.Method == http.MethodDelete
	hasChanges := in.Rotate || in.Models != nil || in.AntigravityMCP != nil
	if in.Revision == 0 || (remove && hasChanges) || (!remove && !hasChanges) ||
		(in.Models != nil && (len(in.Models) == 0 || len(in.Models) > 32)) {
		reject(w, 400)
		return
	}
	id := r.PathValue("id")
	var result struct {
		Revision uint64 `json:"revision"`
		Token    string `json:"token,omitempty"`
	}
	code := g.change(r, func(s *overlay) (func(), int) {
		index := slices.IndexFunc(s.Backends, func(b binding) bool { return b.ID == id && b.subscription() })
		if index < 0 {
			return nil, 404
		}
		b := s.Backends[index]
		if b.RunnerRevision != in.Revision || !g.pool.CanChangeRunner(id, in.Revision) {
			return nil, 409
		}
		prior := auth.Key(b.Secret)
		draft := &Gateway{backends: g.backends.Clone(), reverse: maps.Clone(g.reverse)}
		draft.backends.Remove(id)
		delete(draft.reverse, prior)
		var next *scheduler.Worker
		status := http.StatusNoContent
		if remove {
			s.Backends = slices.Delete(s.Backends, index, index+1)
			delete(s.Scheduling, id)
			delete(s.Activated, id)
			delete(s.Draining, id)
		} else {
			changed := in.Rotate
			if in.AntigravityMCP != nil {
				if b.Provider != "antigravity" {
					return nil, 400
				}
				changed = changed || b.AntigravityMCP != *in.AntigravityMCP
				b.AntigravityMCP = *in.AntigravityMCP
			}
			if in.Models != nil {
				models := make([]ModelMapping, len(in.Models))
				for i, m := range in.Models {
					models[i].Model = m
				}
				changed = changed || !slices.Equal(models, b.mappings())
				b.Model, b.Models = "", models
			}
			if !changed {
				return nil, 400
			}
			if in.Rotate {
				result.Token = rand.Text() + rand.Text()
				b.Secret = result.Token
				if g.used[auth.Key(b.Secret)] {
					return nil, 409
				}
			}
			b.RunnerRevision = s.nextRegistration()
			spec, err := draft.register(b)
			if err != nil {
				return nil, 400
			}
			result.Revision = b.RunnerRevision
			s.Backends[index] = b
			next, status = &spec, http.StatusOK
		}
		return func() {
			if old, ok := g.reverse[prior]; ok {
				old.retire()
			}
			if cancel := g.watchers[id]; cancel != nil {
				cancel()
				delete(g.watchers, id)
			}
			g.backends, g.reverse = draft.backends, draft.reverse
			delete(g.used, prior)
			if next != nil {
				g.used[auth.Key(b.Secret)] = true
			}
			g.pool.ChangeRunner(id, next)
			if probe := g.backends.Probe(id); probe != nil && g.monitor != nil {
				g.watch(g.monitor, id, probe)
			}
		}, status
	})
	if code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	if code != http.StatusOK {
		reject(w, code)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, code, result)
}
