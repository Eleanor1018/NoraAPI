//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/clihome"
	"github.com/Eleanor1018/NoraAPI/internal/codex"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

const startupCLI = `#!/bin/sh
set -e
exec 3>>"$CODEX_HOME/events"
if [ "$2" = generate-json-schema ]; then
  echo schema >&3
  mkdir -p "$5/v2"
  echo '{"properties":{"isolatedDynamicTools":{}}}' >"$5/v2/ThreadStartParams.json"
  : >"$5/v2/ThreadInjectItemsParams.json"
  exit 0
fi
id=0
while IFS= read -r req; do
  case "$req" in
    *'"method":"initialize"'*) event=init; result='{}' ;;
    *'"method":"initialized"'*) continue ;;
    *'"method":"account/read"'*) event=auth; result='{"account":{"type":"chatgpt","email":"test@example.org","planType":"free"}}' ;;
    *'"method":"account/rateLimits/read"'*) event=limits; result='{"rateLimits":{},"ordinaryUsageAllowed":true}' ;;
    *'"method":"model/list"'*) event=models; result='{"data":[{"id":"test"}]}' ;;
    *) echo unexpected >&3; exit 1 ;;
  esac
  echo "$event" >&3
  id=$((id+1))
  printf '{"id":%d,"result":%s}\n' "$id" "$result"
done
echo close >&3
`

func TestCodexStartup(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte(startupCLI), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("NORA_CODEX_PLAN", "free")
	t.Setenv("NORA_CODEX_MAX_THREADS", "16")
	id := worker.Identity{ID: "test", Seat: "test", Provider: "codex", AuthMode: account.Subscription, Model: "test"}
	const separate = "schema init auth close init auth limits models close"
	// Stop at gateway URL validation after the synchronous monitor probe.
	const invalidOrigin = "invalid gateway origin"
	for _, tc := range []struct {
		name, reuse         string
		verifyOnly          bool
		plan, wantErr, want string
	}{
		{"reuse", "1", false, "free", invalidOrigin, "schema init auth auth limits models close"},
		{"disabled", "0", false, "free", invalidOrigin, separate},
		{"verify", "1", true, "free", "", separate},
		{"wrong plan", "1", false, "plus", "codex CLI setup failed", "schema init auth close"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.Chmod(home, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CODEX_HOME", home)
			t.Setenv("NORA_CODEX_REUSE", tc.reuse)
			if tc.verifyOnly || tc.reuse == "0" {
				t.Setenv("NORA_CODEX_MAX_THREADS", "invalid")
			}
			cli := codex.Runner{Binary: bin, Account: "test@example.org", ExpectedPlan: tc.plan}
			err := startRunner(t.Context(), cli, id, strings.Repeat("k", 32), "://", "", tc.verifyOnly)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("startup error: %v, want %q", err, tc.wantErr)
			}
			raw, err := os.ReadFile(filepath.Join(home, "events"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(strings.Fields(string(raw)), " "); got != tc.want {
				t.Fatalf("events: %q, want %q", got, tc.want)
			}
			lock, err := clihome.Lock(home)
			if err != nil {
				t.Fatal("CLI profile still locked after shutdown", err)
			}
			lock.Close()
		})
	}
}
