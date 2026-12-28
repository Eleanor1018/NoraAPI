// Package account defines the credential-free part of an authenticated
// Runner heartbeat. Published snapshots are immutable.
package account

const (
	Unconfirmed   = "unconfirmed"
	Verified      = "verified"
	LoginRequired = "login_required"
	Mismatch      = "mismatch"
)

type Snapshot struct {
	RestartRequired bool    `json:"restart_required,omitempty"`
	Plan            string  `json:"plan,omitempty"`
	Login           string  `json:"login"`
	CheckedAt       int64   `json:"checked_at"` // Unix seconds, never the heartbeat time.
	Listed          *bool   `json:"listed,omitempty"`
	Allowed         *bool   `json:"allowed,omitempty"`
	Limited         bool    `json:"limited"` // A previous explicit denial survives missing data.
	Primary         *Window `json:"primary,omitempty"`
	Secondary       *Window `json:"secondary,omitempty"`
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
		s.Plan == Plan(s.Plan) && s.Primary.Valid() && s.Secondary.Valid() && (s.Allowed == nil || s.Limited != *s.Allowed)
}

func (s *Snapshot) Blocked() bool {
	return s != nil && (s.Login == LoginRequired || s.Login == Mismatch || s.Limited)
}

// Antigravity requires positive model evidence on both sides of the worker
// connection. Other CLIs use their model catalog as a diagnostic only.
func (s *Snapshot) CanDispatch(provider string) bool {
	if s.Blocked() {
		return false
	}
	if provider == "antigravity" {
		return s != nil && s.Login == Verified && s.Listed != nil && *s.Listed
	}
	return true
}
