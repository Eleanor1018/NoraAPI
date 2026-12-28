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
	defer m.Close()
	a := m.AccountStatus()
	if time.Since(started) > 7*time.Second || !a.Valid() || a.Login != account.Verified || a.Allowed == nil || !*a.Allowed || a.Listed != nil {
		t.Fatalf("diagnostic call blocked usable snapshot: %+v", a)
	}
}

func TestCloseWaitsForProbeTeardown(t *testing.T) {
	r := probeFixture(t, `
if test -e "$CODEX_HOME/first"; then
  pwd > "$CODEX_HOME/checking"
  exec sleep 20
fi
touch "$CODEX_HOME/first"
echo '{"id":4,"result":{"data":[]}}'`)
	m := account.Monitor(t.Context(), r, "codex", "test", 25*time.Millisecond)
	defer m.Close()
	file := filepath.Join(os.Getenv("CODEX_HOME"), "checking")
	for until := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(file); err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("second check did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.Close()
	raw, err := os.ReadFile(file)
	if err != nil || len(raw) < 2 {
		t.Fatal("missing check directory")
	}
	if _, err := os.Stat(string(raw[:len(raw)-1])); !os.IsNotExist(err) {
		t.Fatal("temporary directory still present")
	}
	lock, err := lockHome()
	if err != nil {
		t.Fatal("home still locked", err)
	}
	lock.Close()
}
