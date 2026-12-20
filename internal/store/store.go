// Package store holds the single-gateway control plane in an authenticated
// snapshot. Model requests never perform database I/O.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type Store struct {
	db      *sql.DB
	box     cipher.AEAD
	kind    string
	version int64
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
	s := &Store{db: db, box: box, kind: kind}
	data, err := s.read(ctx)
	if err != nil {
		db.Close()
		return nil, nil, errors.New("cannot open state database: check connectivity, permissions and master key")
	}
	return s, data, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Kind() string {
	if s == nil {
		return "memory"
	}
	return s.kind
}

func domain(rev int64) []byte { return []byte(fmt.Sprintf("nora-control/v1/%d", rev)) }

func (s *Store) read(ctx context.Context) ([]byte, error) {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS nora_control (
		id INTEGER PRIMARY KEY CHECK(id=1), revision BIGINT NOT NULL, payload BYTEA NOT NULL)`); err != nil {
		return nil, err
	}
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT revision,payload FROM nora_control WHERE id=1").Scan(&s.version, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		if err = s.Save(ctx, []byte("{}")); err != nil {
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
	next := s.version + 1
	blob := s.box.Seal(nil, nil, data, domain(next))
	var result sql.Result
	var err error
	if s.version == 0 {
		result, err = s.db.ExecContext(ctx, "INSERT INTO nora_control (id,revision,payload) VALUES(1,$1,$2)", next, blob)
	} else {
		result, err = s.db.ExecContext(ctx, "UPDATE nora_control SET revision=$1,payload=$2 WHERE id=1 AND revision=$3", next, blob, s.version)
	}
	if err != nil {
		return errors.New("state write failed")
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("state changed outside this gateway")
	}
	s.version = next
	return nil
}
