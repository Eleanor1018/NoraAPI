package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// With oauth-personal enforced, Gemini CLI 0.74.1 authenticates before
// listing models. Only its Google sign-in path writes a fresh active email.
// The model catalog alone (also available anonymously) proves no identity.
func (r Runner) geminiProbe(ctx context.Context, dir string, env []string, model string) (account.Snapshot, error) {
	var home string
	for _, v := range env {
		if path, ok := strings.CutPrefix(v, "GEMINI_CLI_HOME="); ok {
			home = path
		}
	}
	identity := filepath.Join(home, ".gemini", "google_accounts.json")
	if _, err := os.Lstat(identity); !filepath.IsAbs(home) || home == r.Home || !os.IsNotExist(err) {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	out, stderr, exit, err := r.output(ctx, dir, env, []string{"models", "list", "--output-format", "json"})
	if ctx.Err() != nil {
		return account.Snapshot{}, ctx.Err()
	}
	if exit == 41 || (exit == 1 && bytes.Contains(stderr, []byte("Error: FatalAuthenticationError:"))) {
		return account.Snapshot{CheckedAt: time.Now().Unix(), Login: account.LoginRequired}, account.ErrLogin
	}
	if err != nil || exit != 0 {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	info, err := os.Lstat(identity)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	var user struct{ Active string }
	data, err := os.ReadFile(identity)
	if err != nil || json.Unmarshal(data, &user) != nil || user.Active == "" {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	s := account.Snapshot{CheckedAt: time.Now().Unix()}
	if !strings.EqualFold(user.Active, r.Account) {
		s.Login = account.Mismatch
		return s, account.ErrMismatch
	}
	var catalog []struct{ ModelID string }
	if json.Unmarshal(out, &catalog) != nil || len(catalog) == 0 {
		return account.Snapshot{}, turn.ErrUnavailable
	}
	listed := false
	for _, entry := range catalog {
		if entry.ModelID == "" {
			return account.Snapshot{}, turn.ErrUnavailable
		}
		listed = listed || entry.ModelID == model
	}
	s.Login = account.Verified
	if model != "" {
		s.Listed = &listed
	}
	return s, nil
}
