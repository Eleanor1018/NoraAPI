//go:build unix

package textcli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestClaudeSubscriptionLifecycle(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "unrelated")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "unrelated")
	r := Runner{Provider: "claude", Binary: filepath.Join(t.TempDir(), "fixture"), Home: t.TempDir(), Account: "owner@example.org"}
	if err := os.Chmod(r.Home, 0700); err != nil {
		t.Fatal(err)
	}
	const cli = `#!/bin/sh
set -eu
test -z "${ANTHROPIC_API_KEY:-}${CLAUDE_CODE_OAUTH_TOKEN:-}"
test "$HOME" != "$CLAUDE_CONFIG_DIR"
case "$*" in
 *"auth status --json")
 printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"%s","subscriptionType":"max","configDirectory":"%s"}\n' "$(cat "$CLAUDE_CONFIG_DIR/email")" "$CLAUDE_CONFIG_DIR"
 exit 0;;
esac
cat >/dev/null
echo "$HOME" >> "$CLAUDE_CONFIG_DIR/runs"
case "$(cat "$CLAUDE_CONFIG_DIR/state")" in
 org) echo '{"type":"assistant","error":"oauth_org_not_allowed"}';exit 1;;
 revoked) echo '{"type":"result","is_error":true,"api_error_status":401}';exit 1;;
 denied) echo '{"type":"assistant","error":"authentication_failed"}';exit 1;;
 quota) echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}';exit 1;;
esac
echo '{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","utilization":0.31}}'
echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}}}'
echo '{"type":"result","subtype":"success","is_error":false}'
`
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(r.Binary, cli)
	set := func(file, content string) { write(filepath.Join(r.Home, file), content) }
	set("email", r.Account)
	set("state", "ok")
	m := account.Monitor(t.Context(), r, r.Provider, "model", time.Hour)
	defer m.Close()
	req := turn.Request{Model: "model", Input: []json.RawMessage{json.RawMessage(`{"role":"user","content":"hello"}`)}}
	var text string
	run := func(want error) {
		t.Helper()
		if err := m.Run(t.Context(), req, func(e turn.Event) error { text += e.Delta; return nil }); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	run(nil)
	if a := m.AccountStatus(); !a.Valid() || a.Primary == nil || *a.Primary.Used != 31 || a.Plan != "max" || text != "ok" {
		t.Fatal(a, text)
	}
	set("state", "quota")
	run(turn.ErrQuota)
	for _, tc := range []struct{ state, login string }{
		{"denied", account.LoginRequired}, {"revoked", account.LoginRequired}, {"org", account.Mismatch},
	} {
		set("state", tc.state)
		run(turn.ErrUnavailable)
		denied := m.AccountStatus()
		if !denied.Valid() || denied.Login != tc.login || !denied.RestartRequired {
			t.Fatal("remote rejection lost", tc.state)
		}
		// Even a successful local auth status with the original email cannot
		// reset a server-side refusal in the same Runner process.
		local, err := r.Probe(t.Context(), "model", nil)
		if err != nil || local.Login != account.Verified {
			t.Fatal(local, err)
		}
		m.Observe(local)
		set("state", "ok")
		run(turn.ErrUnavailable)
		if m.AccountStatus() != denied {
			t.Fatal("cached identity cleared remote refusal")
		}
		m.Close()
		m = account.Monitor(t.Context(), r, r.Provider, "model", time.Hour)
		defer m.Close()
		run(nil)
	}
	set("email", "other@example.org")
	run(turn.ErrUnavailable)
	if m.AccountStatus().Login != account.Mismatch {
		t.Fatal("switched identity accepted")
	}
	data, err := os.ReadFile(filepath.Join(r.Home, "runs"))
	if err != nil || strings.Count(string(data), "\n") != 8 {
		t.Fatal("unauthorized inference", err)
	}
	for _, home := range strings.Fields(string(data)) {
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatal("temporary profile retained")
		}
	}
}
