package textcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestGeminiProfileIsolation(t *testing.T) {
	profile := t.TempDir()
	for _, tc := range []struct {
		r       Runner
		auth    string
		wantEnv string
	}{
		{Runner{Key: "key"}, "gemini-api-key", "GEMINI_API_KEY=key"},
		{Runner{Home: profile, Account: "test@example.org"}, "oauth-personal", "GOOGLE_APPLICATION_CREDENTIALS=" + filepath.Join(profile, ".gemini", "oauth_creds.json")},
	} {
		t.Run(tc.auth, func(t *testing.T) {
			home := t.TempDir()
			env, args, err := tc.r.geminiConfig(home, []string{"HOME=" + home}, []string{"--model", "m"})
			if err != nil {
				t.Fatal(err)
			}
			for _, pair := range []string{"HOME=" + home, "GEMINI_CLI_HOME=" + home, "NO_BROWSER=true", tc.wantEnv} {
				if !slices.Contains(env, pair) {
					t.Fatalf("missing %s", pair)
				}
			}
			for _, pair := range env {
				if pair != tc.wantEnv && (strings.HasPrefix(pair, "GEMINI_API_KEY=") || strings.HasPrefix(pair, "GOOGLE_APPLICATION_CREDENTIALS=")) {
					t.Fatal("mixed login and key")
				}
			}
			settings, err := os.ReadFile(filepath.Join(home, ".gemini", "settings.json"))
			var config struct {
				Security struct {
					Auth struct {
						SelectedType, EnforcedType string
						UseExternal                bool
					}
				}
				Billing struct{ OverageStrategy string }
			}
			if err != nil || json.Unmarshal(settings, &config) != nil || config.Security.Auth.SelectedType != tc.auth ||
				config.Security.Auth.EnforcedType != tc.auth || config.Security.Auth.UseExternal || config.Billing.OverageStrategy != "never" {
				t.Fatal("auth method or overage not pinned")
			}
			policy := filepath.Join(home, "policy.toml")
			content, err := os.ReadFile(policy)
			if err != nil || string(content) != geminiDenyTools || !slices.Contains(args, policy) || !slices.Contains(args, "-p") {
				t.Fatal("missing deny policy or headless prompt")
			}
		})
	}
	if entries, err := os.ReadDir(profile); err != nil || len(entries) != 0 {
		t.Fatal("modified login directory")
	}
}

func TestGeminiRejectsAmbiguousLogin(t *testing.T) {
	profile := t.TempDir()
	for _, r := range []Runner{
		{}, {Key: "key", Account: "test@example.org"}, {Key: "key", Home: profile, Account: "test@example.org"},
		{Home: profile}, {Home: "relative", Account: "test@example.org"},
	} {
		if _, _, err := r.geminiConfig(t.TempDir(), nil, nil); err == nil {
			t.Fatal("accepted ambiguous authentication mode")
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(profile, ".gemini")); err != nil {
		t.Skip(err)
	}
	r := Runner{Home: profile, Account: "test@example.org"}
	if _, _, err := r.geminiConfig(t.TempDir(), nil, nil); err == nil {
		t.Fatal("accepted linked profile")
	}
}

func TestGeminiToolStats(t *testing.T) {
	for _, tc := range []struct {
		stats string
		want  error
	}{
		{"", nil},
		{`{"input_tokens":3}`, nil},
		{`{"tool_calls":0}`, nil},
		{`{"tool_calls":1}`, turn.ErrToolBlocked},
		{`{"tool_calls":300,"models":{}}`, turn.ErrToolBlocked},
		{`{"tool_calls":"0"}`, turn.ErrUnavailable},
		{`{"tool_calls":null}`, turn.ErrUnavailable},
		{`{"tool_calls":-1}`, turn.ErrUnavailable},
		{`{"tool_calls":0.5}`, turn.ErrUnavailable},
		{`[]`, turn.ErrUnavailable},
	} {
		if got := geminiToolStats(json.RawMessage(tc.stats)); got != tc.want {
			t.Errorf("stats %q: got %v, want %v", tc.stats, got, tc.want)
		}
	}
}
