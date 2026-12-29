// Package account defines the credential-free part of an authenticated
// Runner heartbeat. Published snapshots are immutable.
package account

import "slices"

const (
	Unconfirmed   = "unconfirmed"
	Verified      = "verified"
	LoginRequired = "login_required"
	Mismatch      = "mismatch"
)

type Snapshot struct {
	ModelListings   map[string]bool `json:"model_listings,omitempty"`
	RestartRequired bool            `json:"restart_required,omitempty"`
	Plan            string          `json:"plan,omitempty"`
	Login           string          `json:"login"`
	CheckedAt       int64           `json:"checked_at"` // Unix seconds, never the heartbeat time.
	Listed          *bool           `json:"listed,omitempty"`
	Allowed         *bool           `json:"allowed,omitempty"`
	Limited         bool            `json:"limited"` // A previous explicit denial survives missing data.
	Primary         *Window         `json:"primary,omitempty"`
	Secondary       *Window         `json:"secondary,omitempty"`
}

type Window struct {
	ObservedAt int64 `json:"observed_at,omitempty"` // Event-only reading, distinct from login freshness.
	Used       *int  `json:"used_percent"`
	Minutes    int64 `json:"minutes,omitempty"`
	Reset      int64 `json:"resets_at,omitempty"`
}

func (w *Window) Valid() bool {
	return w == nil || (w.Used != nil && *w.Used >= 0 && *w.Used <= 100 &&
		w.ObservedAt >= 0 && w.ObservedAt <= 253402300799 && w.Minutes >= 0 && w.Minutes <= 5256000 && w.Reset >= 0 && w.Reset <= 253402300799)
}

func (s *Snapshot) Valid() bool {
	return s != nil && s.CheckedAt > 0 && s.CheckedAt <= 253402300799 &&
		(s.Login == Unconfirmed || s.Login == Verified || s.Login == LoginRequired || s.Login == Mismatch) &&
		(!s.RestartRequired || s.Login == LoginRequired || s.Login == Mismatch) &&
		s.Plan == Plan(s.Plan) && s.Primary.Valid() && s.Secondary.Valid() &&
		(s.Allowed == nil || (s.Limited != *s.Allowed && (!*s.Allowed || s.Login == Verified)))
}

func (s *Snapshot) Blocked() bool {
	return s != nil && (s.Login == LoginRequired || s.Login == Mismatch || s.Limited)
}

// SetListings projects a complete local catalog onto the configured grant.
// Missing or truncated catalogs leave the reading unknown.
func (s *Snapshot) SetListings(models []string, catalog map[string]bool) {
	if len(models) == 1 && models[0] != "" {
		listed := catalog[models[0]]
		s.Listed = &listed
	} else if len(models) > 1 {
		s.ModelListings = make(map[string]bool, len(models))
		for _, model := range models {
			s.ModelListings[model] = catalog[model]
		}
	}
}

func (s *Snapshot) ValidFor(models []string) bool {
	if !s.Valid() || (len(models) > 1 && s.Listed != nil) {
		return false
	}
	if s.ModelListings == nil {
		return true
	}
	if len(models) < 2 || len(s.ModelListings) != len(models) {
		return false
	}
	for name := range s.ModelListings {
		if !slices.Contains(models, name) {
			return false
		}
	}
	return true
}

func (s *Snapshot) ListedFor(model string) *bool {
	if s.ModelListings == nil {
		return s.Listed
	}
	if listed, ok := s.ModelListings[model]; ok {
		return &listed
	}
	return nil
}

// Antigravity requires positive model evidence. Other CLIs use their
// catalog as a diagnostic only.
func (s *Snapshot) CanDispatch(provider string) bool {
	if s.Blocked() {
		return false
	}
	if provider != "antigravity" {
		return true
	}
	if s == nil || s.Login != Verified {
		return false
	}
	for _, listed := range s.ModelListings {
		if listed {
			return true
		}
	}
	return s.Listed != nil && *s.Listed
}

func (s *Snapshot) CanDispatchModel(provider, model string) bool {
	if provider == "antigravity" && s != nil && s.ModelListings != nil {
		return !s.Blocked() && s.Login == Verified && s.ModelListings[model]
	}
	return s.CanDispatch(provider)
}
