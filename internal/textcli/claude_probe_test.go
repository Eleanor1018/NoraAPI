package textcli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestClaudeLocalStatus(t *testing.T) {
	r := Runner{Home: t.TempDir(), Account: "Owner@example.org"}
	for _, tc := range []struct {
		name, field string
		value       any
		exit        int
		want        error
		plan        string
	}{
		{"verified", "", nil, 0, nil, "max"},
		{"unknown plan", "subscriptionType", "private", 0, nil, ""},
		{"no plan", "subscriptionType", nil, 0, nil, ""},
		{"logout", "loggedIn", false, 1, account.ErrLogin, ""},
		{"missing login flag", "loggedIn", nil, 0, turn.ErrUnavailable, ""},
		{"nonzero exit", "", nil, 1, turn.ErrUnavailable, ""},
		{"wrong profile", "configDirectory", t.TempDir(), 0, account.ErrMismatch, ""},
		{"missing directory", "configDirectory", nil, 0, account.ErrMismatch, ""},
		{"wrong owner", "email", "other@example.org", 0, account.ErrMismatch, ""},
		{"missing owner", "email", nil, 0, account.ErrMismatch, ""},
		{"third party", "apiProvider", "bedrock", 0, account.ErrMismatch, ""},
		{"API key", "authMethod", "api_key", 0, account.ErrMismatch, ""},
		{"API key helper", "apiKeySource", "apiKeyHelper", 0, account.ErrMismatch, ""},
		{"oauth token", "authMethod", "oauth_token", 0, account.ErrMismatch, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{
				"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
				"configDirectory": r.Home, "email": "owner@example.org", "subscriptionType": "Max",
				"orgId": "private", "orgName": "private",
			}
			if tc.field != "" {
				payload[tc.field] = tc.value
			}
			out, _ := json.Marshal(payload)
			got, err := r.claudeStatus(out, tc.exit)
			if !errors.Is(err, tc.want) || got.Plan != tc.plan || got.Listed != nil || got.Allowed != nil {
				t.Fatalf("snapshot=%+v err=%v", got, err)
			}
			if tc.want != turn.ErrUnavailable && (!got.Valid() || got.Blocked() != (err != nil)) {
				t.Fatalf("invalid snapshot: %+v", got)
			}
			public, _ := json.Marshal(got)
			if strings.Contains(string(public), "private") || strings.Contains(string(public), "@") || strings.Contains(string(public), r.Home) {
				t.Fatal("status leaked profile fields")
			}
		})
	}
}

func TestClaudeProbeUsesOnlyAuthStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mock CLI")
	}
	dir := t.TempDir()
	r := Runner{Binary: filepath.Join(dir, "claude"), Home: t.TempDir(), Account: "owner@example.org"}
	env, _, err := r.claudeConfig(dir, []string{"HOME=" + dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		out  string
		want error
	}{
		{`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`, account.ErrLogin},
		{`broken private response`, turn.ErrUnavailable},
	} {
		script := `#!/bin/sh
[ "$*" = "--safe-mode --setting-sources  auth status --json" ] || exit 3
[ -n "$CLAUDE_CONFIG_DIR" ] && [ -z "$ANTHROPIC_API_KEY" ] || exit 3
echo 'private data' >&2
echo '` + tc.out + `'
exit 1
`
		if err := os.WriteFile(r.Binary, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		_, err := r.claudeProbe(t.Context(), dir, env, "sonnet")
		if err != tc.want {
			t.Fatalf("got %v, want %v", err, tc.want)
		}
	}
}
