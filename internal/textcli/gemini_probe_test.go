package textcli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestGeminiProbeRequiresFreshIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	const fixture = `#!/bin/sh
set -eu
[ "$*" = "models list --output-format json" ]
[ "$GOOGLE_APPLICATION_CREDENTIALS" = "$PROFILE/.gemini/oauth_creds.json" ]
[ "$GEMINI_CLI_HOME" != "$PROFILE" ]
[ "$NO_BROWSER" = true ]
if [ -n "$IDENTITY" ]; then
    printf '%s' "$IDENTITY" > "$GEMINI_CLI_HOME/.gemini/google_accounts.json"
fi
if [ "$CATALOG" = '[{"modelId":"switch"}]' ]; then
    mv "$GOOGLE_APPLICATION_CREDENTIALS" "$PROFILE/old"
    touch "$GOOGLE_APPLICATION_CREDENTIALS"
fi
printf '%s' "$CATALOG"
printf '%s' "$STDERR" >&2
exit "$EXIT"
`
	r := Runner{Home: t.TempDir(), Account: "Owner@example.org", Binary: filepath.Join(t.TempDir(), "gemini")}
	if err := os.WriteFile(r.Binary, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.Home, ".gemini"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Home, ".gemini", "oauth_creds.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	const catalog = `[{"modelId":"gemini-flash"},{"modelId":"gemini-pro"}]`
	const owner = `{"active":"owner@example.org"}`
	const fatal = "Error: FatalAuthenticationError: Manual authorization is required"
	for _, tc := range []struct {
		name, identity, catalog, stderr, exit, model string
		want                                         error
		listed                                       bool
	}{
		{"listed", owner, catalog, "", "0", "gemini-pro", nil, true},
		{"absent", owner, catalog, "", "0", "other", nil, false},
		{"wrong user", `{"active":"other@example.org","old":["owner@example.org"]}`, catalog, "", "0", "", account.ErrMismatch, false},
		{"anonymous catalog", "", catalog, "", "0", "", turn.ErrUnavailable, false},
		{"no active email", `{"active":null}`, catalog, "", "0", "", turn.ErrUnavailable, false},
		{"broken catalog", owner, `[{"modelId":"gemini-pro"},{}]`, "", "0", "gemini-pro", turn.ErrUnavailable, false},
		{"ambiguous", "", catalog, fatal, "1", "", nil, false},
		{"switched", owner, `[{"modelId":"switch"}]`, "", "0", "", nil, false},
		{"auth exit", "", catalog, "", "41", "", account.ErrLogin, false},
		{"network error", owner, catalog, "connection lost", "1", "", turn.ErrUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			env, _, err := r.geminiConfig(home, []string{
				"PROFILE=" + r.Home, "IDENTITY=" + tc.identity, "CATALOG=" + tc.catalog, "STDERR=" + tc.stderr, "EXIT=" + tc.exit,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "listed" {
				models := []string{tc.model, "missing"}
				s, err := r.geminiProbe(t.Context(), home, env, models)
				if err != nil || !s.ValidFor(models) || !s.ModelListings[tc.model] || s.ModelListings["missing"] {
					t.Fatal("wrong multi-model projection", s, err)
				}
				if err := os.Remove(filepath.Join(home, ".gemini", "google_accounts.json")); err != nil {
					t.Fatal(err)
				}
			}
			s, err := r.geminiProbe(t.Context(), home, env, []string{tc.model})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %+v %v", s, err)
			}
			if tc.name == "ambiguous" || tc.name == "switched" {
				if !s.Valid() || s.Login != account.Unconfirmed || s.Listed != nil {
					t.Fatal("ambiguous result", s)
				}
				return
			}
			if err == nil {
				if !s.Valid() || s.Login != account.Verified || s.Listed == nil || *s.Listed != tc.listed ||
					s.Plan != "" || s.Allowed != nil || s.Limited {
					t.Fatalf("unexpected evidence %+v", s)
				}
				if _, err := r.geminiProbe(t.Context(), home, env, []string{tc.model}); !errors.Is(err, turn.ErrUnavailable) {
					t.Fatal("reused identity cache")
				}
			}
			if (tc.want == account.ErrLogin || tc.want == account.ErrMismatch) && (!s.Valid() || !s.Blocked()) {
				t.Fatalf("unblocked %+v", s)
			}
		})
	}
}
