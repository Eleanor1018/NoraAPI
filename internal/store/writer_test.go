package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func TestJournalBackpressureAndShutdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.db")
	key := strings.Repeat("02", 32)
	s, _, err := Open(t.Context(), path, "", key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Simulate a stalled transaction. Inference must not queue behind it.
	s.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 1200 {
			s.EnqueueRequest(makeJournalRecord(i))
		}
	}()
	select {
	case <-done:
		s.mu.Unlock()
	case <-time.After(3 * time.Second):
		s.mu.Unlock()
		t.Fatal("inference blocked on journal I/O")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	lost := s.DroppedRequests()
	if lost == 0 || lost >= 1200 {
		t.Fatal("expected bounded overflow", lost)
	}
	s.EnqueueRequest(makeJournalRecord(1201))
	if s.DroppedRequests() != lost+1 {
		t.Fatal("enqueue after shutdown")
	}
	restored, _, err := Open(t.Context(), path, "", key)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	rows, err := restored.ReadRequests(t.Context())
	if err != nil || len(rows) != 1200-int(lost) {
		t.Fatal("drain", len(rows), err)
	}
	for i, r := range rows {
		if r.ID != fmt.Sprintf("rec-%d", i) {
			t.Fatal("reordered", i)
		}
	}
}

func TestJournalWriteErrorIsCounted(t *testing.T) {
	s, _, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), "", strings.Repeat("03", 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(t.Context(), "DROP TABLE nora_requests"); err != nil {
		t.Fatal(err)
	}
	s.EnqueueRequest(makeJournalRecord(1))
	s.Close()
	if s.DroppedRequests() != 1 {
		t.Fatal("lost write was not reported")
	}
}

// A deadline reached inside pgx can retire the underlying connection. Exercise
// an actual lock wait, not just a context that was cancelled before dispatch.
func TestPostgresJournalDeadlinePreservesControlSession(t *testing.T) {
	dsn := os.Getenv("NORA_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires a disposable PostgreSQL database")
	}
	ctx := t.Context()
	s, _, err := Open(ctx, "", dsn, strings.Repeat("01", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	blocker, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	tx, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "LOCK TABLE nora_requests IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	err = s.AppendRequests(deadline, []telemetry.Record{makeJournalRecord(1)})
	if err == nil || deadline.Err() != context.DeadlineExceeded {
		t.Fatalf("expected lock wait deadline, got %v", err)
	}
	if err := s.conn.PingContext(ctx); err != nil {
		t.Fatal("control lock session lost", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadRequests(ctx); err != nil {
		t.Fatal("journal did not recover", err)
	}
}
