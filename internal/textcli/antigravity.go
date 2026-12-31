package textcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// This profile targets agy 1.6.4. It must not inherit any configured agents,
// project files, other Google credentials or conversation databases.
const agyVersion = "1.6.4"
const agyCredential = "antigravity-oauth-token-unified"

const agyAgent = `---
name: nora
description: Answer with text only
mainAgent: true
subagent: false
tools: []
excludeDefaultComponents: true
commandExecutionPolicy: "off"
---

# System Prompt
` + transcriptTask + " Do not call tools."

const agySettings = `{"allowNonWorkspaceAccess":false,"toolPermission":"strict","permissions":{"deny":["read_file(*)","write_file(*)","read_url(*)","execute_url(*)","command(*)","mcp(*)"]}}`

// agy still declares manage_task for a tool-free agent. Deny before dispatch,
// stop after one invocation and independently reject tool steps on stdout.
const agyHooks = `{
  "block-tools":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"printf '%s\\n' '{\"decision\":\"deny\",\"reason\":\"text only\"}'","timeout":5}]}]},
  "one-turn":{"PostInvocation":[{"command":"printf '%s\\n' '{\"terminationBehavior\":\"terminate\"}'"}]}
}`

func (r Runner) agyLoginFile() string {
	return filepath.Join(r.Home, ".gemini", "antigravity-cli", agyCredential)
}

func (r Runner) agyConfig(home string, env, args []string) ([]string, []string, error) {
	if !filepath.IsAbs(r.Home) || strings.TrimSpace(r.Account) == "" || r.Key != "" || runtime.GOOS == "windows" {
		return nil, nil, turn.ErrUnavailable
	}
	login := r.agyLoginFile()
	for _, name := range []string{filepath.Join(r.Home, ".gemini"), filepath.Dir(login), login} {
		info, err := os.Lstat(name)
		if os.IsNotExist(err) {
			return nil, nil, account.ErrLogin
		}
		if err != nil || (name != login && !info.IsDir()) || (name == login && (!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0)) {
			return nil, nil, turn.ErrUnavailable
		}
	}
	root := filepath.Join(home, ".gemini")
	config := filepath.Join(root, "config")
	auth := filepath.Join(root, "antigravity-cli")
	// agy 1.6.4 looks for a platform-specific empty marker before
	// consulting the unified login. Keep the marker local to this turn.
	marker := filepath.Join(root, "antigravity-unified-session")
	if runtime.GOOS == "linux" {
		marker = filepath.Join(auth, agyCredential+"-session")
	}
	if os.MkdirAll(filepath.Join(config, "agents"), 0700) != nil ||
		os.Mkdir(auth, 0700) != nil ||
		os.WriteFile(filepath.Join(config, "agents", "nora.md"), []byte(agyAgent), 0600) != nil ||
		os.WriteFile(filepath.Join(config, "hooks.json"), []byte(agyHooks), 0600) != nil ||
		os.WriteFile(marker, nil, 0600) != nil ||
		os.Symlink(login, filepath.Join(auth, agyCredential)) != nil {
		return nil, nil, turn.ErrUnavailable
	}
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	args = append(args, "--no-server", "--agent", "nora", "--disable-slash-commands", "--input-format", "stream-json", "--settings", agySettings)
	return env, args, nil
}

// On macOS a different HOME alone does not prevent access to the desktop
// Keychain via /usr/bin/security. Only the CLI and the policy shell may run.
const agySandbox = `(version 1)
(allow default)
(deny file-read-data file-write* (subpath (param "DESKTOP")))
(allow file-read-data (literal (param "AGY")))
(allow file-read-data file-write* (literal (param "LOGIN")) (subpath (param "SESSION")))
(deny process-exec)
(allow process-exec (literal (param "AGY")) (literal "/bin/sh") (literal "/bin/bash"))
`

func (r Runner) agyMacCommand(ctx context.Context, dir string, args []string) *exec.Cmd {
	path, err := exec.LookPath(r.Binary)
	home, e := os.UserHomeDir()
	if err != nil || e != nil {
		return exec.CommandContext(ctx, "")
	}
	params := []string{}
	for _, pair := range [][2]string{{"AGY", path}, {"DESKTOP", home}, {"LOGIN", r.agyLoginFile()}, {"SESSION", filepath.Dir(dir)}} {
		p, err := filepath.EvalSymlinks(pair[1])
		if err != nil || !filepath.IsAbs(p) {
			return exec.CommandContext(ctx, "")
		}
		params = append(params, "-D", pair[0]+"="+p)
		if pair[0] == "AGY" {
			path = p
		}
	}
	params = append(params, "-p", agySandbox, path)
	return exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(params, args...)...)
}
