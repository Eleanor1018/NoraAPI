package textcli

import (
	"path/filepath"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func (r Runner) claudeConfig(home string, env, args []string) ([]string, []string, error) {
	config := r.Home
	switch {
	case config == "" && r.Account == "" && validKey(r.Key):
		config = filepath.Join(home, ".claude")
		env = append(env, "ANTHROPIC_API_KEY="+r.Key)
		args = append(args, "--bare")
	case filepath.IsAbs(config) && strings.TrimSpace(r.Account) != "" && r.Key == "":
		// --bare skips stored logins. Safe mode preserves the official login
		// while disabling custom hooks, agents and project instructions.
		args = append(args, "--safe-mode", "--setting-sources", "")
	default:
		return nil, nil, turn.ErrUnavailable
	}
	env = append(env, "CLAUDE_CONFIG_DIR="+config, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	args = append(args, "-p", "--tools", "", "--strict-mcp-config", "--disable-slash-commands",
		"--permission-mode", "dontAsk", "--no-session-persistence", "--verbose", "--include-partial-messages")
	return env, args, nil
}
