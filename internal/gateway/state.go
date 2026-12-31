package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/scheduler"
	"github.com/Eleanor1018/NoraAPI/internal/store"
)

// Keep durable operator changes separate from the read-only deployment file.
// Only Store sees the serialized overlay. Never use it as an HTTP response.
type seatSpec struct {
	ID       string `json:"id"`
	Capacity int    `json:"capacity"`
}

type binding struct {
	RunnerRevision uint64 `json:"runner_revision,omitempty"`
	BackendConfig
	Secret   string        `json:"secret"`
	Version  uint64        `json:"version,omitempty"`
	Check    *channelCheck `json:"check,omitempty"`
	Disabled bool          `json:"disabled,omitempty"`
}

type keyInfo struct {
	keyPolicy
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Seat    string    `json:"seat"`
	Project string    `json:"project,omitempty"`
	Created time.Time `json:"created_at"`
	Revoked bool      `json:"revoked"`
}

type issuedKey struct {
	keyInfo
	Digest auth.Digest
}

type overlay struct {
	RegistrationSeq uint64                      `json:",omitempty"`
	Scheduling      map[string]scheduler.Policy `json:",omitempty"`
	Seats           []seatSpec
	Backends        []binding
	Keys            []issuedKey
	Projects        map[string]project
	Activated       map[string]bool
	Draining        map[string]bool
	Paused          map[string]bool `json:",omitempty"` // Pre-v0.7 only Codex could pause a seat.
	PausedProviders map[string][]string
}

type control struct {
	writer sync.Mutex // serialize management changes without blocking inference
	db     *store.Store
	state  overlay
	used   map[auth.Digest]bool

	// Status only. Revocation removes the credential from g.keys immediately.
	revokedLeases map[string]*keyBudget
}

func (s overlay) clone() overlay {
	return overlay{RegistrationSeq: s.RegistrationSeq, Scheduling: maps.Clone(s.Scheduling), Projects: maps.Clone(s.Projects), Seats: slices.Clone(s.Seats), Backends: slices.Clone(s.Backends), Keys: slices.Clone(s.Keys),
		Activated: maps.Clone(s.Activated), Draining: maps.Clone(s.Draining), PausedProviders: maps.Clone(s.PausedProviders)}
}

// A JSON field alone cannot fence old gateways: they ignore unknown fields,
// then authorize project and restricted keys as ordinary seat credentials.
// Prefix new state inside the encrypted payload so legacy decoders fail closed.
const controlV2 = "nora-control-v2\n"

func (g *Gateway) restore(data []byte, owners map[string]bool) error {
	s := overlay{Activated: map[string]bool{}, Draining: map[string]bool{}, PausedProviders: map[string][]string{}}
	if len(data) > 0 {
		data = bytes.TrimPrefix(data, []byte(controlV2))
		if json.Unmarshal(data, &s) != nil {
			return errors.New("invalid control state")
		}
	}
	for _, seat := range s.Seats {
		if owners[seat.ID] {
			return errors.New("stored seat conflicts with deployment inventory")
		}
		owners[seat.ID] = true
		g.pool.Extend([]scheduler.Seat{{ID: seat.ID, Capacity: seat.Capacity, Managed: true}}, nil)
	}
	for id := range owners {
		g.clients[id] = g.client(id)
	}
	if s.Projects == nil {
		s.Projects = map[string]project{}
	}
	for id, p := range s.Projects {
		if id != p.ID || !identifier.MatchString(id) || !owners[p.Seat] || !validName(p.Name) {
			return errors.New("invalid stored project")
		}
	}
	for _, k := range s.Keys {
		if !owners[k.Seat] || !k.valid() || g.used[k.Digest] || (k.Project != "" && s.Projects[k.Project].Seat != k.Seat) {
			return errors.New("stored key conflicts with deployment inventory")
		}
		g.used[k.Digest] = true
		if !k.Revoked {
			g.keys[k.Digest] = newAccessKey(k.keyInfo)
		}
	}
	for i, b := range s.Backends {
		if b.subscription() {
			// Existing managed bindings predate editable registrations.
			if b.RunnerRevision == 0 {
				b.RunnerRevision = 1
				s.Backends[i] = b
			}
			s.RegistrationSeq = max(s.RegistrationSeq, b.RunnerRevision)
		}
		digest := auth.Key(b.Secret)
		if !owners[b.Seat] || g.used[digest] {
			return errors.New("stored backend conflicts with deployment inventory")
		}
		spec, err := g.register(b)
		if err != nil {
			return err
		}
		if b.Version != 0 {
			if b.Kind != scheduler.API || s.Activated[b.ID] || !b.validChannelState() {
				return errors.New("invalid stored channel state")
			}
			spec.Version = b.Version
		}
		g.pool.Extend(nil, []scheduler.Worker{spec})
		g.used[digest] = true
	}
	for id, policy := range s.Scheduling {
		// Deployment-file instances can disappear between restarts.
		if _, _, exists := g.pool.Policy(id); !exists {
			delete(s.Scheduling, id)
		} else if !g.pool.SetPolicy(id, policy) {
			return errors.New("invalid stored scheduling policy")
		}
	}
	for id := range s.Activated {
		g.pool.Activate(id)
	}
	for id := range s.Draining {
		g.pool.Drain(id, true)
	}
	if s.PausedProviders == nil {
		s.PausedProviders = map[string][]string{}
	}
	for id, paused := range s.Paused {
		if _, current := s.PausedProviders[id]; paused && !current {
			s.PausedProviders[id] = []string{"codex"}
		}
	}
	s.Paused = nil
	for id, providers := range s.PausedProviders {
		// A previously paused static seat may no longer be deployed.
		if !owners[id] {
			continue
		}
		for _, provider := range providers {
			if account.Mode(provider, account.Subscription) == "" || !g.pool.SetPaused(id, provider, true) {
				return errors.New("invalid stored subscription pause")
			}
		}
	}
	g.state = s
	return nil
}

// Keep the pre-v0.7 Codex pause field in storage for rollback. Compute it
// from the current provider list so resuming a seat cannot leave stale flags.
func (s overlay) encode() ([]byte, error) {
	s.Paused = map[string]bool{}
	for id, providers := range s.PausedProviders {
		if slices.Contains(providers, "codex") {
			s.Paused[id] = true
		}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(s.Projects) > 0 || slices.ContainsFunc(s.Backends, func(b binding) bool { return b.Version != 0 || len(b.Models) != 0 }) ||
		slices.ContainsFunc(s.Keys, func(k issuedKey) bool {
			return k.Project != "" || k.Models != nil || k.ExpiresAt != nil || k.MaxConcurrency != 0 || k.RPM != 0
		}) {
		raw = append([]byte(controlV2), raw...)
	}
	return raw, nil
}

// The caller holds writer. Changes become visible only after the durable write.
func (g *Gateway) commit(ctx context.Context, next overlay, publish func()) error {
	if g.db != nil {
		raw, err := next.encode()
		if err != nil {
			return err
		}
		if err = g.db.Save(ctx, raw); err != nil {
			return err
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = next
	publish()
	return nil
}

func (g *Gateway) status(w http.ResponseWriter, r *http.Request) {
	g.mu.RLock()
	type keyStatus struct {
		keyInfo
		Expired bool `json:"expired"`
		Active  int  `json:"active"`
	}
	now := time.Now()
	keys := make([]keyStatus, 0, len(g.state.Keys))
	for _, k := range g.state.Keys {
		info := keyStatus{keyInfo: k.keyInfo, Expired: k.expired(now)}
		if live := g.keys[k.Digest]; live != nil {
			info.Active = live.active
		} else if budget := g.revokedLeases[k.ID]; budget != nil {
			info.Active = budget.active
		}
		keys = append(keys, info)
	}
	projects := slices.AppendSeq(make([]project, 0, len(g.state.Projects)), maps.Values(g.state.Projects))
	slices.SortFunc(projects, func(a, b project) int {
		return cmp.Or(cmp.Compare(a.Seat, b.Seat), cmp.Compare(a.Name, b.Name))
	})
	s := g.pool.Status()
	channels := g.channelViews(&s)
	g.mu.RUnlock()
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, struct {
		scheduler.Status
		Channels []channelView `json:"channels"`
		Projects []project     `json:"projects"`
		Keys     []keyStatus   `json:"keys"`
		Storage  string        `json:"storage"`
	}{s, channels, projects, keys, g.db.Kind()})
}
