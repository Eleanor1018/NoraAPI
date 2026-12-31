package textcli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// In Gemini CLI 0.74.1, models list silently falls back to a default catalog
// after failed authentication unless enforcedType is set.
const geminiSettings = `{
  "security":{"disableYoloMode":true,"auth":{"selectedType":%[1]q,"enforcedType":%[1]q,"useExternal":false}},
  "billing":{"overageStrategy":"never"},
  "telemetry":{"enabled":false},"privacy":{"usageStatisticsEnabled":false},
  "general":{"enableAutoUpdate":false},"tools":{"core":[]},
  "hooksConfig":{"enabled":false},"skills":{"enabled":false},
  "admin":{"extensions":{"enabled":false},"mcp":{"enabled":false},"skills":{"enabled":false}},
  "advanced":{"ignoreLocalEnv":true}
}`

const geminiDenyTools = `[[rule]]
toolName = "*"
decision = "deny"
priority = 999
`

func (r Runner) geminiConfig(home string, env, args []string) ([]string, []string, error) {
	var auth string
	switch {
	case r.Home == "" && r.Account == "" && validKey(r.Key):
		auth = "gemini-api-key"
		env = append(env, "GEMINI_API_KEY="+r.Key, "GOOGLE_GENAI_API_VERSION=v1beta")
	case filepath.IsAbs(r.Home) && strings.TrimSpace(r.Account) != "" && r.Key == "":
		auth = "oauth-personal"
		// Only the official CLI opens the login file. Give it a fresh profile
		// for identity discovery, settings, refreshed tokens and chat history.
		config := filepath.Join(r.Home, ".gemini")
		credentials := filepath.Join(config, "oauth_creds.json")
		for _, path := range []string{config, credentials} {
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				break // Let the CLI report a missing login.
			}
			if err != nil || (path == config && !info.IsDir()) || (path == credentials && !info.Mode().IsRegular()) {
				return nil, nil, turn.ErrUnavailable
			}
		}
		env = append(env, "GOOGLE_APPLICATION_CREDENTIALS="+credentials)
	default:
		return nil, nil, turn.ErrUnavailable
	}

	dir := filepath.Join(home, ".gemini")
	policy := filepath.Join(home, "policy.toml")
	// An empty .gemini/.env stops the CLI searching parent directories.
	if os.Mkdir(dir, 0700) != nil ||
		os.WriteFile(filepath.Join(dir, ".env"), nil, 0600) != nil ||
		os.WriteFile(filepath.Join(dir, "settings.json"), []byte(fmt.Sprintf(geminiSettings, auth)), 0600) != nil ||
		os.WriteFile(policy, []byte(geminiDenyTools), 0600) != nil {
		return nil, nil, turn.ErrUnavailable
	}
	env = append(env, "GEMINI_CLI_HOME="+home, "GEMINI_CLI_TRUST_WORKSPACE=true", "NO_BROWSER=true")
	args = append(args, "--policy", policy, "-p", "Answer the last user message in the supplied JSON conversation. Do not use tools.")
	return env, args, nil
}

// Gemini CLI reports cumulative tool activity in stream-json result frames.
// A successful exit cannot make a tool-bearing turn valid for a text Runner.
func geminiToolStats(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var stats struct {
		Calls json.RawMessage `json:"tool_calls"`
	}
	if json.Unmarshal(raw, &stats) != nil {
		return turn.ErrUnavailable
	}
	if len(stats.Calls) == 0 {
		return nil
	}
	var calls *uint64
	if json.Unmarshal(stats.Calls, &calls) != nil || calls == nil {
		return turn.ErrUnavailable
	}
	if *calls != 0 {
		return turn.ErrToolBlocked
	}
	return nil
}
