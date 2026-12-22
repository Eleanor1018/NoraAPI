// Package store holds the single-gateway control plane in an authenticated
// snapshot. Model requests never perform database I/O.
package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type Store struct {
	writer       requestWriter
	mu           sync.Mutex
	db           *sql.DB
	conn         *sql.Conn
	box          cipher.AEAD
	kind         string
	version      int64
	journalTable string
	journalInit  string
}

// Open requires a separate, stable master key. Never derive it from the
// operator token: rotating administrative access must not orphan the data.
func Open(ctx context.Context, path, postgres, master string) (*Store, []byte, error) {
	key, err := hex.DecodeString(master)
	if err != nil || len(key) != 32 {
		return nil, nil, errors.New("NORA_MASTER_KEY must be 32 bytes encoded as 64 hex characters")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, nil, err
	}
	var driver, source, kind string
	switch {
	case path != "" && postgres == "":
		file, err := filepath.Abs(path)
		if err != nil {
			return nil, nil, err
		}
		if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return nil, nil, err
		}
		f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return nil, nil, err
		}
		if err = f.Close(); err != nil {
			return nil, nil, err
		}
		driver, source, kind = "sqlite", file, "sqlite"
	case path == "" && postgres != "":
		driver, source, kind = "pgx", postgres, "postgres"
	default:
		return nil, nil, errors.New("select one database: -db or NORA_DATABASE_URL")
	}
	db, err := sql.Open(driver, source)
	if err != nil {
		return nil, nil, errors.New("invalid state database configuration")
	}
	db.SetMaxOpenConns(1)
	if kind == "postgres" {
		// Reserve one extra session for the best-effort request journal.
		db.SetMaxOpenConns(2)
	}
	s := &Store{db: db, box: box, kind: kind}
	// A pinned connection owns the lock for its entire lifetime. Never let
	// database/sql silently reconnect a process with stale authorization state.
	s.conn, err = db.Conn(ctx)
	if err != nil || !s.acquire(ctx) {
		s.Close()
		return nil, nil, errors.New("cannot acquire control database: check access or stop the other gateway")
	}
	data, err := s.read(ctx)
	if err != nil {
		s.Close()
		return nil, nil, errors.New("cannot open state database: check connectivity, permissions and master key")
	}
	if err = s.ensureJournal(ctx, s.conn); err != nil {
		s.Close()
		return nil, nil, errors.New("cannot open state database: check connectivity, permissions and master key")
	}
	return s, data, nil
}

func (s *Store) acquire(ctx context.Context) bool {
	if s.kind == "postgres" {
		var held bool
		return s.conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(1313821249, 1)").Scan(&held) == nil && held
	}
	// Force the exclusive lock now, including on an existing database.
	if _, err := s.conn.ExecContext(ctx, "PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		return false
	}
	if _, err := s.conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		return false
	}
	_, err := s.conn.ExecContext(ctx, "COMMIT")
	return err == nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.writer.close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// Monitor stops a PostgreSQL gateway when the session holding its lock dies.
// A restart must reload the latest control snapshot and acquire a new lock.
func (s *Store) Monitor(ctx context.Context, lost func()) {
	if s.kind != "postgres" {
		return
	}
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			probe, cancel := context.WithTimeout(ctx, 15*time.Second)
			s.mu.Lock()
			err := s.conn.PingContext(probe)
			s.mu.Unlock()
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					lost()
				}
				return
			}
		}
	}
}
func (s *Store) Kind() string {
	if s == nil {
		return "memory"
	}
	return s.kind
}

func domain(rev int64) []byte { return []byte(fmt.Sprintf("nora-control/v1/%d", rev)) }

func (s *Store) read(ctx context.Context) ([]byte, error) {
	if _, err := s.conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS nora_control (
		id INTEGER PRIMARY KEY CHECK(id=1), revision BIGINT NOT NULL, payload BYTEA NOT NULL)`); err != nil {
		return nil, err
	}
	var sealed []byte
	err := s.conn.QueryRowContext(ctx, "SELECT revision,payload FROM nora_control WHERE id=1").Scan(&s.version, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		if err = s.save(ctx, []byte("{}")); err != nil {
			return nil, err
		}
		return []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	return s.box.Open(nil, nil, sealed, domain(s.version))
}

// Save is called by the serialized control writer. A stale process cannot
// overwrite a newer revision. Publish the corresponding live change only
// after the database has committed the compare-and-swap.
func (s *Store) Save(ctx context.Context, data []byte) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(ctx, data)
}

func (s *Store) save(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	next := s.version + 1
	blob := s.box.Seal(nil, nil, data, domain(next))
	var result sql.Result
	var err error
	if s.version == 0 {
		result, err = s.conn.ExecContext(ctx, "INSERT INTO nora_control (id,revision,payload) VALUES(1,$1,$2)", next, blob)
	} else {
		result, err = s.conn.ExecContext(ctx, "UPDATE nora_control SET revision=$1,payload=$2 WHERE id=1 AND revision=$3", next, blob, s.version)
	}
	if err == nil {
		var count int64
		count, err = result.RowsAffected()
		if err == nil && count != 1 {
			return errors.New("state changed outside this gateway")
		}
	}
	if err != nil {
		// A lost acknowledgement does not imply rollback. Only accept the
		// exact ciphertext issued for this revision, never another writer's.
		verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		var saved []byte
		if s.conn.QueryRowContext(verify, "SELECT payload FROM nora_control WHERE id=1 AND revision=$1", next).Scan(&saved) != nil || !bytes.Equal(saved, blob) {
			return errors.New("state write failed")
		}
	}
	s.version = next
	return nil
}
