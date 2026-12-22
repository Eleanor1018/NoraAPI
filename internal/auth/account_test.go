package auth

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountFile(t *testing.T) {
	const email, password = "owner@example.test", "  deliberate spaces!  "
	a, err := NewAccount(email, password)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewAccount(email, password)
	if err != nil || a.PasswordHash == b.PasswordHash {
		t.Fatal("password salts must be independent")
	}
	path := filepath.Join(t.TempDir(), "admin.json")
	data, err := json.Marshal(a)
	if err != nil || strings.Contains(string(data), password) {
		t.Fatal("unsafe account serialization")
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := ReadAccount(path)
	if err != nil || !saved.Verify("OWNER@example.test", password) || saved.Verify(email, strings.TrimSpace(password)) || saved.Verify("unknown@example.test", password) {
		t.Fatal("account verification mismatch")
	}
	for _, raw := range []string{"{}", strings.Replace(string(data), "m=32768", "m=0", 1), strings.Repeat("a", 4097)} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadAccount(path); err == nil {
			t.Fatal("invalid account accepted")
		}
	}
}
