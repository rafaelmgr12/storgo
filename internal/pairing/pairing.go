// Package pairing records which device may read the folder of a node, and which
// node a destination trusts. It knows no files, messages or TLS.
package pairing

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/rafaelmgr12/storgo/internal/pairing/pairingdb"
	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrOtherKey means that the database belongs to another node key.
var ErrOtherKey = errors.New("pairings belong to another node key")

// DB is an open pairing.db. It is safe for concurrent use.
type DB struct {
	db      *sql.DB
	queries *pairingdb.Queries
	now     func() time.Time
}

// Open opens the database at path for the node whose key has the given
// fingerprint. A new or reset database adopts that key. The caller closes it.
func Open(ctx context.Context, path, fingerprint string) (*DB, error) {
	d, err := open(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := d.adopt(ctx, fingerprint); err != nil {
		return nil, errors.Join(err, d.Close())
	}
	return d, nil
}

func open(ctx context.Context, path string) (*DB, error) {
	db, err := sqlitedb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open pairings: %w", err)
	}
	if err := sqlitedb.Migrate(ctx, db, migrations); err != nil {
		return nil, errors.Join(fmt.Errorf("pairing schema: %w", err), db.Close())
	}
	return &DB{db: db, queries: pairingdb.New(db), now: time.Now}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.db.Close() }

func (d *DB) adopt(ctx context.Context, fingerprint string) error {
	return d.update(ctx, func(q *pairingdb.Queries) error {
		got, err := q.GetSelf(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read node key: %w", err)
		}
		switch got {
		case fingerprint:
			return nil
		case "":
			return q.SetSelf(ctx, fingerprint)
		default:
			return ErrOtherKey
		}
	})
}

// update runs fn in one transaction.
func (d *DB) update(ctx context.Context, fn func(q *pairingdb.Queries) error) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(d.queries.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit()
}
