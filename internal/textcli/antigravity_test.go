//go:build unix

package textcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func agyFixture(t *testing.T) Runner {
	t.Helper()
	r := Runner{Provider: "antigravity", Binary: filepath.Join(t.TempDir(), "agy"), Account: "owner@example.org", Home: t.TempDir()}
	if os.Chmod(r.Home, 0700) != nil || os.MkdirAll(filepath.Dir(r.agyLoginFile()), 0700) != nil || os.WriteFile(r.agyLoginFile(), []byte("fixture"), 0600) != nil {
		t.Fatal("fixture")
	}
	return r
}

func TestAntigravityProfile(t *testing.T) {
	r := agyFixture(t)
	t.Setenv("GEMINI_API_KEY", "unrelated")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "unrelated")
	t.Setenv("NORA_WORKER_KEY", "unrelated")
	if err := os.WriteFile(filepath.Join(filepath.Dir(r.agyLoginFile()), "settings.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var dir string
	check := func(s session) error {
		dir = filepath.Dir(s.dir)
		if dir == r.Home || strings.Contains(strings.Join(s.env, " "), "unrelated") {
			t.Fatal("inherited profile")
		}
		root := filepath.Join(dir, ".gemini", "antigravity-cli")
		marker := filepath.Join(dir, ".gemini", "antigravity-unified-session")
		other := filepath.Join(root, "antigravity-oauth-token-unified-session")
		want := 1
		if runtime.GOOS == "linux" {
			marker, other = other, marker
			want = 2
		}
		files, err := os.ReadDir(root)
		if err != nil || len(files) != want {
			t.Fatal("unexpected files in isolated login directory")
		}
		if target, err := os.Readlink(filepath.Join(root, agyCredential)); err != nil || target != r.agyLoginFile() {
			t.Fatal("expected dedicated login link")
		}
		if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
			t.Fatal("expected private empty session marker")
		}
		if _, err := os.Lstat(other); !os.IsNotExist(err) {
			t.Fatal("unexpected session marker for another platform")
		}
		return nil
	}
	if err := r.withSession("gemini-test", check); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("left temporary session")
	}
	r.Key = "conflict"
	if err := r.withSession("gemini-test", check); !errors.Is(err, turn.ErrUnavailable) {
		t.Fatal("accepted API key")
	}
	r.Key = ""
	if os.Chmod(r.agyLoginFile(), 0644) != nil || r.withSession("gemini-test", check) == nil {
		t.Fatal("public file")
	}
	if os.Remove(r.agyLoginFile()) != nil || !errors.Is(r.withSession("gemini-test", check), account.ErrLogin) {
		t.Fatal("missing file")
	}
	if os.Symlink(r.Home, r.agyLoginFile()) != nil || r.withSession("gemini-test", check) == nil {
		t.Fatal("followed redirect")
	}
}

func TestAntigravityProbe(t *testing.T) {
	r := agyFixture(t)
	write := func(script string) {
		if err := os.WriteFile(r.Binary, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(`case "$*" in
"login --status") echo 'Signed in as OWNER@example.org (Google OAuth).';;
"models") printf 'gemini-test\tGemini\n';;
"usage --json") echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.73}]}]}}}';;
*) exit 1;;
esac`)
	var early account.Snapshot
	a, err := r.Probe(t.Context(), "gemini-test", func(s account.Snapshot) { early = s })
	if err != nil || !a.Valid() || !early.Valid() || early.Login != account.Verified || early.Listed == nil || !*early.Listed || early.Primary != nil || a.Primary == nil || *a.Primary.Used != 27 || a.Blocked() {
		t.Fatal("failed probe", err, a, early)
	}
	models := []string{"gemini-t", "gemini-test"}
	a, err = r.ProbeModels(t.Context(), models, nil)
	if err != nil || !a.ValidFor(models) || a.Listed != nil || !a.CanDispatchModel(r.Provider, "gemini-test") || a.CanDispatchModel(r.Provider, "gemini-t") || a.Primary == nil {
		t.Fatal("incorrect model or quota scope", a, err)
	}
	a, err = r.Probe(t.Context(), "gemini-t", nil)
	if err != nil || a.Listed == nil || *a.Listed || a.Primary != nil {
		t.Fatal("accepted prefix")
	}
	for _, tt := range []struct {
		script string
		want   error
	}{
		{`echo 'Signed in as someone@example.org (Google OAuth).'`, account.ErrMismatch},
		{`echo 'Signed in as owner@example.org (Other).'`, turn.ErrUnavailable},
		{`echo 'Error: not signed in' >&2; exit 1`, account.ErrLogin},
	} {
		write(tt.script)
		if _, err := r.Probe(t.Context(), "gemini-test", nil); !errors.Is(err, tt.want) {
			t.Fatal(err)
		}
	}
}
func TestAntigravityQuota(t *testing.T) {
	for _, tc := range []struct {
		remaining string
		want      int
	}{{"null", -1}, {"1.1", -1}, {"-0.01", -1}, {"0", 100}, {"0.001", 99}, {"1", 0}} {
		a := account.Snapshot{Login: account.Verified, CheckedAt: 100}
		applyAgyQuota(&a, []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"other","window":"weekly","remaining_fraction":0},{"id":"gemini-weekly","window":"weekly","remaining_fraction":`+tc.remaining+`,"reset_time":"2029-01-01T00:00:00Z"}]}]}}}`))
		if !a.Valid() || a.Blocked() != (tc.want == 100) || (tc.want < 0) != (a.Allowed == nil) || (tc.want >= 0 && (a.Primary == nil || *a.Primary.Used != tc.want || a.Primary.Reset == 0 || a.Primary.Minutes != 10080)) {
			t.Fatal(tc, a)
		}
	}
}

// Run the test binary as a CLI whose embedded server is slow to shut down.
func TestAgyTerminalGrace(t *testing.T) {
	if os.Getenv("NORA_TEST_AGY_TERMINAL") == "child" {
		fmt.Println(`{"event":"init","conversation_id":"a","init":{"model":"gemini-test"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"a","step_type":"agent_response","state":"DONE","text_delta":"ok"}}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"a","num_turns":1,"response":"ok","status":"SUCCESS"}}`)
		time.Sleep(2200 * time.Millisecond)
		os.Exit(0)
	}
	r := agyFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r.Binary = exe
	err = r.withSession("gemini-test", func(s session) error {
		s.env = append(s.env, "NORA_TEST_AGY_TERMINAL=child")
		s.args = []string{"-test.run=^TestAgyTerminalGrace$"}
		return r.stream(t.Context(), s, nil, func(turn.Event) error { return nil }, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
}
