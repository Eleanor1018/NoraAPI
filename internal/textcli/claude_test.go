package textcli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeIsolatedLoginModes(t *testing.T) {
	home, config := t.TempDir(), t.TempDir()
	const email = "owner@example.org"
	const key = "test-key"
	for _, r := range []Runner{{Home: config, Account: email}, {Key: key}} {
		env, args, err := r.claudeConfig(home, []string{"HOME=" + home}, []string{"--model", "sonnet", "--output-format", "stream-json"})
		if err != nil {
			t.Fatal(err)
		}
		subscription := r.Home != ""
		wantDir := filepath.Join(home, ".claude")
		if subscription {
			wantDir = config
		}
		if !slices.Contains(env, "HOME="+home) || !slices.Contains(env, "CLAUDE_CONFIG_DIR="+wantDir) ||
			slices.Contains(env, "ANTHROPIC_API_KEY="+key) == subscription ||
			slices.Contains(args, "--bare") == subscription || slices.Contains(args, "--safe-mode") != subscription {
			t.Fatalf("unexpected login mode: %v %v", env, args)
		}
		for _, flag := range []string{"--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--include-partial-messages"} {
			if !slices.Contains(args, flag) {
				t.Errorf("missing %s", flag)
			}
		}
		argLine := strings.Join(args, " ")
		if !strings.Contains(argLine, "--tools  ") || !strings.Contains(argLine, "--permission-mode dontAsk") ||
			strings.Contains(argLine, key) || strings.Contains(argLine, email) || strings.Contains(strings.Join(env, " "), email) {
			t.Errorf("invalid isolation: %v %v", args, env)
		}
	}
	for _, r := range []Runner{{}, {Home: config}, {Account: email}, {Key: key, Account: email},
		{Home: config, Account: email, Key: key}, {Home: "relative", Account: email}, {Key: "bad key"}} {
		if _, _, err := r.claudeConfig(home, nil, nil); err == nil {
			t.Errorf("accepted ambiguous or incomplete credentials: %+v", r)
		}
	}
}
