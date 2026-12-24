//go:build unix

package codex

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
)

func probeFixture(t *testing.T, modelList string) Runner {
	t.Helper()
	home := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(t.TempDir(), "probe")
	script := `#!/bin/sh
read -r init
echo '{"id":1,"result":{}}'
read -r initialized
read -r auth
echo '{"id":2,"result":{"account":{"type":"chatgpt","email":"test@invalid.example"}}}'
read -r usage
echo '{"id":3,"result":{"rateLimits":{},"ordinaryUsageAllowed":true}}'
read -r models
` + modelList
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return Runner{Binary: bin, Account: "test@invalid.example"}
}

func TestSlowDiscoveryPreservesAllowance(t *testing.T) {
	r := probeFixture(t, "exec sleep 20")
	started := time.Now()
	m := r.Monitor(t.Context(), "test")
	a := m.AccountStatus()
	if time.Since(started) > 7*time.Second || !a.Valid() || a.Login != account.Verified || a.Allowed == nil || !*a.Allowed || a.Listed != nil {
		t.Fatalf("diagnostic call blocked usable snapshot: %+v", a)
	}
}
