// Package catalog persists the explicit selection advertised by one node.
package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/rafaelmgr12/storgo/internal/store"
	_ "modernc.org/sqlite"
)

const PageSize = 256

var ErrUnavailable = errors.New("catalog unavailable")

const table = `CREATE TABLE shared_objects (
 object_id TEXT PRIMARY KEY COLLATE BINARY
   CHECK(length(object_id)=64 AND object_id NOT GLOB '*[^0-9a-f]*'),
 available INTEGER NOT NULL CHECK(available IN (0,1))
) WITHOUT ROWID`
const index = `CREATE INDEX listed_objects ON shared_objects(available,object_id)`

type Catalog struct {
	db      *sql.DB
	objects *store.ObjectStore
	maxSize int64
}

// Open validates every selection before serving pages. The count includes
// missing and corrupt objects, whose membership is retained for recovery.
func Open(ctx context.Context, root string, objects *store.ObjectStore, maxSize int64) (*Catalog, int, error) {
	path, err := filepath.Abs(filepath.Join(root, "catalog.db"))
	if err != nil {
		return nil, 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, 0, err
	}
	if err := errors.Join(f.Chmod(0600), f.Close()); err != nil {
		return nil, 0, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := u.Query()
	for _, setting := range []string{"busy_timeout(2000)", "journal_mode(DELETE)", "synchronous(FULL)"} {
		q.Add("_pragma", setting)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, 0, err
	}
	db.SetMaxOpenConns(1)
	c := &Catalog{db: db, objects: objects, maxSize: maxSize}
	if err = c.init(ctx); err != nil {
		db.Close()
		return nil, 0, fmt.Errorf("catalog schema: %w", err)
	}
	count, err := c.refresh(ctx)
	if err != nil {
		db.Close()
		return nil, 0, fmt.Errorf("check catalog: %w", err)
	}
	return c, count, nil
}

func (c *Catalog) Close() error { return c.db.Close() }

func (c *Catalog) init(ctx context.Context) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version, count int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'`).Scan(&count); err != nil {
		return err
	}
	switch {
	case version == 0 && count == 0:
		for _, s := range []string{table, index, "PRAGMA user_version=1"} {
			if _, err = tx.ExecContext(ctx, s); err != nil {
				return err
			}
		}
	case version == 1 && count == 2:
		var matches int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE sql IN (?,?)", table, index).Scan(&matches); err != nil {
			return err
		}
		if matches != 2 {
			return errors.New("unexpected catalog schema")
		}
	default:
		return fmt.Errorf("unsupported catalog schema (version %d)", version)
	}
	return tx.Commit()
}

func (c *Catalog) verify(id string) error {
	r, size, err := c.objects.OpenVerified(id)
	if err != nil {
		return err
	}
	if err := r.Close(); err != nil {
		return err
	}
	if size > c.maxSize {
		return store.ErrInvalidObjectSize
	}
	return nil
}

// Set changes membership without touching the stored bytes.
func (c *Catalog) Set(ctx context.Context, id string, shared bool) error {
	if !store.ValidObjectID(id) {
		return store.ErrInvalidObjectID
	}
	query := "DELETE FROM shared_objects WHERE object_id=?"
	if shared {
		if err := c.verify(id); err != nil {
			return err
		}
		query = `INSERT INTO shared_objects(object_id,available) VALUES(?,1)
   ON CONFLICT(object_id) DO UPDATE SET available=1`
	}
	if _, err := c.db.ExecContext(ctx, query, id); err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	return nil
}

type Page struct {
	IDs  []string
	Next string
}

// List returns at most PageSize available IDs strictly after the cursor.
func (c *Catalog) List(ctx context.Context, after string) (Page, error) {
	if after != "" && !store.ValidObjectID(after) {
		return Page{}, store.ErrInvalidObjectID
	}
	return c.page(ctx, after, true)
}

func (c *Catalog) page(ctx context.Context, after string, onlyAvailable bool) (Page, error) {
	query := "SELECT object_id FROM shared_objects WHERE object_id > ?"
	if onlyAvailable {
		query += " AND available=1"
	}
	rows, err := c.db.QueryContext(ctx, query+" ORDER BY object_id LIMIT ?", after, PageSize+1)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	p := Page{IDs: []string{}}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return Page{}, err
		}
		if !store.ValidObjectID(id) {
			return Page{}, store.ErrInvalidObjectID
		}
		if len(p.IDs) == PageSize {
			p.Next = p.IDs[PageSize-1]
			continue
		}
		p.IDs = append(p.IDs, id)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	return p, nil
}

// No open SQL rows or transaction while hashing files. Startup owns the
// catalog exclusively until all batches have been checked.
func (c *Catalog) refresh(ctx context.Context) (int, error) {
	var unavailable int
	var after string
	for {
		p, err := c.page(ctx, after, false)
		if err != nil {
			return 0, err
		}
		available := make([]bool, len(p.IDs))
		for i, id := range p.IDs {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			available[i] = c.verify(id) == nil
			if !available[i] {
				unavailable++
			}
		}
		if len(p.IDs) > 0 {
			if err := c.updateBatch(ctx, p.IDs, available); err != nil {
				return 0, err
			}
		}
		if p.Next == "" {
			return unavailable, nil
		}
		after = p.Next
	}
}

func (c *Catalog) updateBatch(ctx context.Context, ids []string, available []bool) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE shared_objects SET available=? WHERE object_id=?", available[i], id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
