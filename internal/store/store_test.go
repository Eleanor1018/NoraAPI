package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealedSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	testStore(t, path, "")
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("vendor-secret")) {
		t.Fatal("plaintext or unreadable database")
	}
}

func TestPostgres(t *testing.T) {
	dsn := os.Getenv("NORA_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires a fresh, disposable PostgreSQL database")
	}
	testStore(t, "", dsn)
}

func testStore(t *testing.T, path, dsn string) {
	t.Helper()
	ctx := t.Context()
	key := strings.Repeat("01", 32)
	first, _, err := Open(ctx, path, dsn, key)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := Open(ctx, path, dsn, key)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	data := []byte(`{"token":"vendor-secret"}`)
	if err = first.Save(ctx, data); err != nil {
		t.Fatal(err)
	}
	first.Close()
	if second.Save(ctx, []byte("{}")) == nil {
		t.Fatal("stale writer clobbered state")
	}
	if _, _, err := Open(ctx, path, dsn, strings.Repeat("02", 32)); err == nil {
		t.Fatal("wrong key accepted")
	}
	store, got, err := Open(ctx, path, dsn, key)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if !bytes.Equal(data, got) {
		t.Fatal("restart lost snapshot")
	}
}
