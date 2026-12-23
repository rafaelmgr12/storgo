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

	"github.com/rafaelmgr12/storgo/internal/catalog/catalogdb"
	"github.com/rafaelmgr12/storgo/internal/store"
	_ "modernc.org/sqlite"
)

const PageSize = 256

var ErrUnavailable = errors.New("catalog unavailable")

type Catalog struct {
	db      *sql.DB
	queries *catalogdb.Queries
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
	c := &Catalog{db: db, queries: catalogdb.New(db), objects: objects, maxSize: maxSize}
	if err = migrate(ctx, db, migrations); err != nil {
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
	var err error
	if shared {
		if err := c.verify(id); err != nil {
			return err
		}
		err = c.queries.Share(ctx, id)
	} else {
		err = c.queries.Unshare(ctx, id)
	}
	if err != nil {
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
	return page(c.queries.ListAvailable(ctx, catalogdb.ListAvailableParams{
		AfterID: after, PageSize: PageSize + 1,
	}))
}

func page(ids []string, err error) (Page, error) {
	if err != nil {
		return Page{}, err
	}
	for _, id := range ids {
		if !store.ValidObjectID(id) {
			return Page{}, store.ErrInvalidObjectID
		}
	}
	p := Page{IDs: ids}
	if len(ids) > PageSize {
		p.IDs = ids[:PageSize]
		p.Next = p.IDs[PageSize-1]
	}
	return p, nil
}

// No open SQL rows or transaction while hashing files. Startup owns the
// catalog exclusively until all batches have been checked.
func (c *Catalog) refresh(ctx context.Context) (int, error) {
	var unavailable int
	var after string
	for {
		p, err := page(c.queries.ListSelected(ctx, catalogdb.ListSelectedParams{
			AfterID: after, PageSize: PageSize + 1,
		}))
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
	q := c.queries.WithTx(tx)
	for i, id := range ids {
		if err := q.SetAvailability(ctx, catalogdb.SetAvailabilityParams{
			ObjectID: id, Available: available[i],
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}
