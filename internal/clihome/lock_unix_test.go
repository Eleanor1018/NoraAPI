//go:build unix

package clihome

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDedicatedProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	personal := filepath.Join(home, ".claude")
	profile := filepath.Join(home, "accounts", "one")
	alias := filepath.Join(home, "alias")
	for _, path := range []string{personal, profile} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(personal, alias); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{home, personal, alias, "relative", "/"} {
		if f, err := Lock(bad); err == nil {
			f.Close()
			t.Fatalf("accepted %s", bad)
		}
	}
	f, err := Lock(profile)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := Lock(profile); err == nil {
		other.Close()
		t.Fatal("concurrent lock")
	}
	f.Close()
	if f, err = Lock(profile); err != nil {
		t.Fatal(err)
	}
	f.Close()
}
