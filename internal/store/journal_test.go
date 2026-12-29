package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func TestJournalSQLite(t *testing.T) {
	var nilStore *Store
	if got, err := nilStore.ReadRequests(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("nil store ReadRequests = (%v, %v)", got, err)
	}
	if err := nilStore.AppendRequests(t.Context(), []telemetry.Record{makeJournalRecord(1)}); err != nil {
		t.Fatalf("nil store AppendRequests = %v", err)
	}

	path := filepath.Join(t.TempDir(), "state.db")
	testJournal(t, path, "", "")

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"req-secret-id",
		"seat-alpha",
		"key-public-1",
		"model-secret-test",
		"backend-east",
		"reason-detail",
	} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("plaintext %q leaked in database file", secret)
		}
	}
}

func TestJournalMigrationSQLite(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.db")
	key := strings.Repeat("01", 32)

	s, _, err := Open(ctx, path, "", key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(ctx, "DROP TABLE "+defaultJournalTable); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening an existing control DB creates the missing journal table before loading.
	s, _, err = Open(ctx, path, "", key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.ReadRequests(ctx); err != nil || len(got) != 0 {
		t.Fatalf("ReadRequests after migration = (%d, %v)", len(got), err)
	}

	// Dropping and resetting init still creates the table before loading.
	if _, err := s.conn.ExecContext(ctx, "DROP TABLE "+defaultJournalTable); err != nil {
		t.Fatal(err)
	}
	s.journalInit = ""
	if got, err := s.ReadRequests(ctx); err != nil || len(got) != 0 {
		t.Fatalf("ReadRequests lazy create = (%d, %v)", len(got), err)
	}
}

func TestJournalPostgres(t *testing.T) {
	dsn := os.Getenv("NORA_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires a fresh, disposable PostgreSQL database")
	}
	table := fmt.Sprintf("nora_requests_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			return
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = db.ExecContext(ctx, "DROP TABLE IF EXISTS "+table)
	})
	testJournal(t, "", dsn, table)
}

func testJournal(t *testing.T, path, dsn, table string) {
	t.Helper()
	ctx := t.Context()
	key := strings.Repeat("01", 32)

	open := func() *Store {
		t.Helper()
		s, _, err := Open(ctx, path, dsn, key)
		if err != nil {
			t.Fatal(err)
		}
		if table != "" {
			s.journalTable = table
		}
		return s
	}

	s := open()
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()

	tbl := s.requestTable()

	// Empty journal read and empty batch append.
	if got, err := s.ReadRequests(ctx); err != nil || len(got) != 0 {
		t.Fatalf("initial ReadRequests = (%d, %v)", len(got), err)
	}
	if err := s.AppendRequests(ctx, nil); err != nil {
		t.Fatalf("empty AppendRequests = %v", err)
	}

	// Round-trip all fields including nil vs zero pointers.
	r0 := telemetry.Record{
		ID:         "req-secret-id",
		StartedAt:  time.Date(2026, 12, 22, 10, 0, 0, 123456000, time.UTC),
		Seat:       "seat-alpha",
		KeyID:      "key-public-1",
		Model:      "model-secret-test",
		Protocol:   "responses",
		Provider:   "codex",
		Backend:    "backend-east",
		Kind:       "runner",
		Stream:     true,
		Status:     200,
		Outcome:    telemetry.Completed,
		Transport:  "sse",
		Reason:     "reason-detail",
		QueueMS:    0,
		DispatchMS: int64Ptr(0),
		RunnerPath: &telemetry.RunnerPath{Mode: "new", Fallback: "no_checkpoint", Decision: "text"},
		FirstMS:    int64Ptr(0),
		DurationMS: 345,
		Candidates: 2,
		Affinity:   true,
		Usage: telemetry.Usage{
			Input:  int64Ptr(10),
			Output: int64Ptr(0),
			Total:  int64Ptr(10),
			Cached: nil,
		},
	}
	r1 := telemetry.Record{
		ID:         "req-second",
		StartedAt:  time.Date(2026, 12, 22, 10, 0, 1, 0, time.UTC),
		Seat:       "seat-beta",
		KeyID:      "key-public-2",
		Model:      "gpt-5",
		Protocol:   "chat",
		Provider:   "openai",
		Backend:    "backend-west",
		Kind:       "cli",
		Stream:     true,
		Status:     200,
		Outcome:    telemetry.Incomplete,
		Transport:  "eof",
		Reason:     "missing_terminal",
		QueueMS:    0,
		FirstMS:    nil,
		DurationMS: 500,
		Candidates: 1,
		Affinity:   false,
		Usage: telemetry.Usage{
			Cached: int64Ptr(5),
		},
	}
	if err := s.AppendRequests(ctx, []telemetry.Record{r0, r1}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadRequests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []telemetry.Record{r0, r1}) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, []telemetry.Record{r0, r1})
	}

	// Restart persistence.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	got, err = s.ReadRequests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []telemetry.Record{r0, r1}) {
		t.Fatalf("restart mismatch:\ngot:  %+v\nwant: %+v", got, []telemetry.Record{r0, r1})
	}

	// Concurrent Save, AppendRequests, and ReadRequests share the pinned conn safely.
	var wg sync.WaitGroup
	errCh := make(chan error, 3)
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 10 {
			if err := s.Save(ctx, []byte(fmt.Sprintf(`{"rev":%d}`, i))); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 10 {
			batch := []telemetry.Record{
				makeJournalRecord(i*2 + 1),
				makeJournalRecord(i*2 + 2),
			}
			if err := s.AppendRequests(ctx, batch); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 10 {
			if _, err := s.ReadRequests(ctx); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent store op failed: %v", err)
	}

	// Bounded 4096-row ring wraparound across multiple batches.
	batch1 := make([]telemetry.Record, 2500)
	for i := range batch1 {
		batch1[i] = makeJournalRecord(i)
	}
	batch2 := make([]telemetry.Record, 2000)
	for i := range batch2 {
		batch2[i] = makeJournalRecord(2500 + i)
	}
	if err := s.AppendRequests(ctx, batch1); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRequests(ctx, batch2); err != nil {
		t.Fatal(err)
	}
	got, err = s.ReadRequests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != journalLimit {
		t.Fatalf("wrapped len = %d, want %d", len(got), journalLimit)
	}
	firstWant := 4500 - journalLimit
	for i, rec := range got {
		wantID := fmt.Sprintf("rec-%d", firstWant+i)
		if rec.ID != wantID {
			t.Fatalf("wrapped[%d].ID = %q, want %q", i, rec.ID, wantID)
		}
	}
	var count int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+tbl).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != journalLimit {
		t.Fatalf("db row count = %d, want %d", count, journalLimit)
	}

	// Restart preserves wrapped oldest-first order.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	got, err = s.ReadRequests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != journalLimit {
		t.Fatalf("post-restart wrapped len = %d, want %d", len(got), journalLimit)
	}
	if got[0].ID != fmt.Sprintf("rec-%d", firstWant) || got[journalLimit-1].ID != "rec-4499" {
		t.Fatalf("post-restart wrapped range = %q..%q", got[0].ID, got[journalLimit-1].ID)
	}

	// Single oversized batch (>4096) keeps newest 4096 without duplicate-slot conflict.
	oversized := make([]telemetry.Record, journalLimit+104)
	for i := range oversized {
		rec := makeJournalRecord(i)
		rec.ID = fmt.Sprintf("over-%d", i)
		oversized[i] = rec
	}
	if err := s.AppendRequests(ctx, oversized); err != nil {
		t.Fatal(err)
	}
	got, err = s.ReadRequests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != journalLimit {
		t.Fatalf("oversized len = %d, want %d", len(got), journalLimit)
	}
	if got[0].ID != "over-104" || got[journalLimit-1].ID != fmt.Sprintf("over-%d", len(oversized)-1) {
		t.Fatalf("oversized range = %q..%q", got[0].ID, got[journalLimit-1].ID)
	}

	// Domain separation: ciphertext from nora_control at same seq must fail decryption.
	var ctrlRev int64
	var ctrlPayload []byte
	if err := s.conn.QueryRowContext(ctx, "SELECT revision,payload FROM nora_control WHERE id=1").Scan(&ctrlRev, &ctrlPayload); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(ctx, "DELETE FROM "+tbl); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(ctx, "INSERT INTO "+tbl+" (slot,seq,payload) VALUES($1,$2,$3)", requestSlot(ctrlRev), ctrlRev, ctrlPayload); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadRequests(ctx); err == nil {
		t.Fatal("accepted nora_control ciphertext under request journal domain")
	}

	// AAD binds seq: changing seq while preserving slot must fail decryption.
	if _, err := s.conn.ExecContext(ctx, "DELETE FROM "+tbl); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRequests(ctx, []telemetry.Record{r0}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(ctx, "UPDATE "+tbl+" SET seq=$1 WHERE slot=0", int64(journalLimit+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadRequests(ctx); err == nil {
		t.Fatal("accepted modified seq with mismatched AAD")
	}

	// Slot mismatch tampering must fail.
	if _, err := s.conn.ExecContext(ctx, "DELETE FROM "+tbl); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRequests(ctx, []telemetry.Record{r0}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(ctx, "UPDATE "+tbl+" SET slot=1 WHERE slot=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadRequests(ctx); err == nil {
		t.Fatal("accepted row moved to wrong ring slot")
	}

	// Wrong key must fail ReadRequests.
	if _, err := s.conn.ExecContext(ctx, "DELETE FROM "+tbl); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRequests(ctx, []telemetry.Record{r0}); err != nil {
		t.Fatal(err)
	}
	origBox := s.box
	s.box = mustTestAEAD(t, strings.Repeat("02", 32))
	if _, err := s.ReadRequests(ctx); err == nil {
		t.Fatal("accepted journal decrypted with wrong key")
	}
	s.box = origBox

	// Cancelled operations must fail cleanly without breaking subsequent ops or Close.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.AppendRequests(canceled, []telemetry.Record{r1}); err == nil {
		t.Fatal("expected error for cancelled AppendRequests")
	}
	if _, err := s.ReadRequests(canceled); err == nil {
		t.Fatal("expected error for cancelled ReadRequests")
	}
	got, err = s.ReadRequests(ctx)
	if err != nil || len(got) != 1 || got[0].ID != r0.ID {
		t.Fatalf("store unhealthy after cancelled ops: (%d, %v)", len(got), err)
	}
	if err := s.AppendRequests(canceled, []telemetry.Record{r1}); err == nil {
		t.Fatal("expected error for cancelled AppendRequests before Close")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close after failure = %v", err)
	}
	s = nil
}

func makeJournalRecord(n int) telemetry.Record {
	return telemetry.Record{
		ID:         fmt.Sprintf("rec-%d", n),
		StartedAt:  time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Millisecond),
		Seat:       "seat-1",
		KeyID:      "key-1",
		Model:      "gpt-5",
		Protocol:   "responses",
		Provider:   "openai",
		Backend:    "api-1",
		Kind:       "api",
		Stream:     true,
		Status:     200,
		Outcome:    telemetry.Completed,
		Transport:  "sse",
		QueueMS:    1,
		DurationMS: 10,
		Candidates: 1,
	}
}

func int64Ptr(v int64) *int64 { return &v }

func mustTestAEAD(t *testing.T, hexKey string) cipher.AEAD {
	t.Helper()
	raw, err := hex.DecodeString(hexKey)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		t.Fatal(err)
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	return box
}
