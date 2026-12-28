//go:build unix

package textcli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		files, err := os.ReadDir(root)
		if err != nil || len(files) != 1 || files[0].Name() != agyCredential || files[0].Type() != os.ModeSymlink {
			t.Fatal("expected only dedicated login link")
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
