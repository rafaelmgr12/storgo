package sqlitedb

import (
	"errors"
	"fmt"
	"io"

	"github.com/golang-migrate/migrate/v4/database"
)

// batchDriver belongs to one migration transaction. SQLite locks the file.
// The caller keeps the pool. Migrate alone commits and publishes user_version.
type batchDriver struct {
	version int
	dirty   bool
	apply   func(version int, body string) error
}

func (b *batchDriver) Open(string) (database.Driver, error) {
	return nil, errors.New("migration requires an existing transaction")
}

func (b *batchDriver) Drop() error   { return errors.New("cannot drop a storgo database") }
func (b *batchDriver) Close() error  { return nil }
func (b *batchDriver) Lock() error   { return nil }
func (b *batchDriver) Unlock() error { return nil }

func (b *batchDriver) Version() (int, bool, error) {
	if b.version == 0 {
		return database.NilVersion, b.dirty, nil
	}
	return b.version, b.dirty, nil
}

func (b *batchDriver) SetVersion(target int, dirty bool) error {
	// Only Run can advance the version. A missing up file would otherwise
	// be marked clean by golang-migrate without executing any SQL.
	want := b.version
	if dirty {
		want++
	}
	if target != want {
		return fmt.Errorf("migration target %d, expected %d", target, want)
	}
	b.dirty = dirty
	return nil
}

func (b *batchDriver) Run(r io.Reader) error {
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if err := b.apply(b.version+1, string(body)); err != nil {
		return err
	}
	b.version++
	return nil
}
