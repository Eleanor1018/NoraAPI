package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

const (
	journalLimit        = telemetry.DefaultHistoryCapacity
	journalBatchSize    = 256
	defaultJournalTable = "nora_requests"
)

func requestDomain(seq int64) []byte {
	return []byte(fmt.Sprintf("nora-requests/v1/%d", seq))
}

func requestSlot(seq int64) int {
	return int((seq - 1) % journalLimit)
}

func (s *Store) requestTable() string {
	if s.journalTable != "" {
		return s.journalTable
	}
	return defaultJournalTable
}

// SQLite holds an exclusive file lock, so its transactions share the pinned
// session and mutex. PostgreSQL has exactly one spare session. A canceled
// journal query can discard that session without losing the advisory lock.
func (s *Store) journalConn(ctx context.Context) (*sql.Conn, func(), error) {
	if s.kind == "postgres" {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return nil, nil, err
		}
		return conn, func() { _ = conn.Close() }, nil
	}
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	return s.conn, s.mu.Unlock, nil
}

func (s *Store) ensureJournal(ctx context.Context, conn *sql.Conn) error {
	table := s.requestTable()
	if s.journalInit == table {
		return nil
	}
	ddl := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
		slot INTEGER PRIMARY KEY CHECK(slot >= 0 AND slot < %d),
		seq BIGINT NOT NULL UNIQUE CHECK(seq > 0),
		payload BYTEA NOT NULL)`, table, journalLimit)
	if _, err := conn.ExecContext(ctx, ddl); err != nil {
		return err
	}
	s.journalInit = table
	return nil
}

// ReadRequests loads up to 4096 encrypted request records, oldest first.
func (s *Store) ReadRequests(ctx context.Context) ([]telemetry.Record, error) {
	if s == nil {
		return nil, nil
	}
	conn, release, err := s.journalConn(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := s.ensureJournal(ctx, conn); err != nil {
		return nil, err
	}
	rows, err := conn.QueryContext(ctx, "SELECT slot,seq,payload FROM "+s.requestTable()+" ORDER BY seq ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []telemetry.Record
	for rows.Next() {
		var (
			slot   int
			seq    int64
			sealed []byte
		)
		if err := rows.Scan(&slot, &seq, &sealed); err != nil {
			return nil, err
		}
		if seq <= 0 || slot != requestSlot(seq) {
			return nil, errors.New("corrupt request journal entry")
		}
		plain, err := s.box.Open(nil, nil, sealed, requestDomain(seq))
		if err != nil {
			return nil, errors.New("cannot decrypt request journal")
		}
		var rec telemetry.Record
		if err := json.Unmarshal(plain, &rec); err != nil {
			return nil, errors.New("corrupt request journal entry")
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > journalLimit {
		out = out[len(out)-journalLimit:]
	}
	return out, nil
}

// AppendRequests encrypts and appends records into the bounded 4096-row ring.
func (s *Store) AppendRequests(ctx context.Context, items []telemetry.Record) error {
	if s == nil || len(items) == 0 {
		return nil
	}
	if len(items) > journalLimit {
		items = items[len(items)-journalLimit:]
	}
	encoded := make([][]byte, len(items))
	for i := range items {
		raw, err := json.Marshal(items[i])
		if err != nil {
			return err
		}
		encoded[i] = raw
	}

	conn, release, err := s.journalConn(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := s.ensureJournal(ctx, conn); err != nil {
		return err
	}

	table := s.requestTable()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var maxSeq int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM "+table).Scan(&maxSeq); err != nil {
		return err
	}

	for start := 0; start < len(encoded); start += journalBatchSize {
		end := min(start+journalBatchSize, len(encoded))
		chunk := encoded[start:end]
		args := make([]any, 0, len(chunk)*3)
		var b strings.Builder
		b.WriteString("INSERT INTO ")
		b.WriteString(table)
		b.WriteString(" (slot,seq,payload) VALUES ")
		for i, raw := range chunk {
			if i > 0 {
				b.WriteByte(',')
			}
			seq := maxSeq + int64(start+i) + 1
			slot := requestSlot(seq)
			blob := s.box.Seal(nil, nil, raw, requestDomain(seq))
			base := i * 3
			fmt.Fprintf(&b, "($%d,$%d,$%d)", base+1, base+2, base+3)
			args = append(args, slot, seq, blob)
		}
		b.WriteString(" ON CONFLICT (slot) DO UPDATE SET seq=excluded.seq,payload=excluded.payload")
		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
