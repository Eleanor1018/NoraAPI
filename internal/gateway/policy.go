package gateway

import (
	"net/http"
	"slices"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/backend"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type keyPolicy struct {
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Models    []string   `json:"models,omitempty"`
}

type policyInput struct {
	ExpiresAt *string  `json:"expires_at"`
	Models    []string `json:"models"`
	AllModels bool     `json:"all_models"`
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
		allowed := g.pool.Models(k.Seat)
		for _, model := range input.Models {
			if _, ok := slices.BinarySearch(allowed, model); !ok {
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

func (k keyInfo) session(hint string) string {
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
		if ok && k.allows(m) && (protocol == "" || protocol == route.Protocol) {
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
	if !ok || route.Protocol != protocol || !g.pool.Publishes(k.Seat, model, id) {
		return nil, backend.Route{}, "model_unavailable"
	}
	return k, route, ""
}

func (w *responseWriter) deny(r *http.Request, reason string) {
	w.record.Reason = reason
	switch reason {
	case "model_unavailable":
		protocolError(w, r, turn.ErrModel)
	default:
		publicError(w, r, http.StatusUnauthorized)
	}
}
