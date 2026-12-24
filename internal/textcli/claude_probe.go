package textcli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// auth status checks the local identity, not model entitlements or usage.
// Never return stdout, stderr, or an error that may include login details.
func (r Runner) claudeProbe(ctx context.Context, dir string, env []string, _ string) (account.Snapshot, error) {
	args := []string{"--safe-mode", "--setting-sources", "", "auth", "status", "--json"}
	out, _, exit, err := r.output(ctx, dir, env, args)
	if ctx.Err() != nil {
		return account.Snapshot{}, ctx.Err()
	}
	// Exit 1 carries the structured logged-out status.
	if err != nil && exit != 1 {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	return r.claudeStatus(out, exit)
}

func (r Runner) claudeStatus(out []byte, exit int) (account.Snapshot, error) {
	var status struct {
		LoggedIn                                               *bool
		AuthMethod, APIProvider, APIKeySource, ConfigDirectory string
		Email, SubscriptionType                                string
	}
	if json.Unmarshal(out, &status) != nil || status.LoggedIn == nil {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	s := account.Snapshot{CheckedAt: time.Now().Unix()}
	if !*status.LoggedIn {
		s.Login = account.LoginRequired
		return s, account.ErrLogin
	}
	if exit != 0 {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	if status.AuthMethod != "claude.ai" || status.APIProvider != "firstParty" ||
		(status.APIKeySource != "" && status.APIKeySource != "none") ||
		!filepath.IsAbs(status.ConfigDirectory) || filepath.Clean(status.ConfigDirectory) != filepath.Clean(r.Home) ||
		status.Email == "" || !strings.EqualFold(status.Email, r.Account) {
		s.Login = account.Mismatch
		return s, account.ErrMismatch
	}
	s.Login = account.Verified
	plan := strings.ToLower(status.SubscriptionType)
	switch plan {
	case "pro", "max", "team", "enterprise", "free":
		s.Plan = plan
	}
	return s, nil
}
