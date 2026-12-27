package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
)

// Migrate applies the pending migrations/*.sql files and advances user_version
// in one transaction. It rejects gaps, schema drift and newer versions.
func Migrate(ctx context.Context, db *sql.DB, files fs.FS) error {
	paths, err := fs.Glob(files, "migrations/*.sql")
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if len(paths) == 0 || version < 0 || version > len(paths) {
		return fmt.Errorf("unsupported schema (version %d)", version)
	}

	if err := upgrade(ctx, tx, files, paths, version); err != nil {
		return err
	}
	if version < len(paths) {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", len(paths))); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func upgrade(ctx context.Context, tx *sql.Tx, files fs.FS, paths []string, version int) (err error) {
	reference, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, reference.Close()) }()
	reference.SetMaxOpenConns(1)
	replay := func(v int, body string) error {
		if _, err := reference.ExecContext(ctx, body); err != nil {
			return fmt.Errorf("validate %s: %w", paths[v-1], err)
		}
		return nil
	}
	apply := func(v int, body string) error {
		if err := replay(v, body); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, body); err != nil {
			return fmt.Errorf("apply %s: %w", paths[v-1], err)
		}
		return nil
	}

	driver := &batchDriver{version: version, apply: apply}
	src, err := migrationSource(files, paths)
	if err != nil {
		return err
	}
	engine, err := migrate.NewWithInstance("embedded", src, "storgo", driver)
	if err != nil {
		return errors.Join(err, src.Close(), driver.Close())
	}
	defer func() {
		sourceErr, driverErr := engine.Close()
		err = errors.Join(err, sourceErr, driverErr)
	}()

	// Rebuild the installed schema without reapplying data changes.
	for i := range version {
		body, err := readStep(src, i+1)
		if err != nil {
			return err
		}
		if err := replay(i+1, body); err != nil {
			return err
		}
	}
	if err := checkSchema(ctx, tx, reference); err != nil {
		return err
	}
	if version == len(paths) {
		return nil
	}

	// Limit the library to one reader at a time. Up can leave future
	// migration buffers waiting for a consumer after a failed step.
	for _, path := range paths[version:] {
		if err := engine.Steps(1); err != nil {
			return fmt.Errorf("migrate %s: %w", path, err)
		}
	}
	if driver.dirty || driver.version != len(paths) {
		return fmt.Errorf("incomplete migration at version %d", driver.version)
	}
	return checkSchema(ctx, tx, reference)
}

func checkSchema(ctx context.Context, tx *sql.Tx, reference *sql.DB) error {
	// SQLite stores each table, index, view and trigger definition separately.
	// Compare them in a stable order, including boundaries between statements.
	const schema = `SELECT json_group_array(sql ORDER BY type, name)
		FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'`
	var got, want string
	if err := tx.QueryRowContext(ctx, schema).Scan(&got); err != nil {
		return err
	}
	if err := reference.QueryRowContext(ctx, schema).Scan(&want); err != nil {
		return err
	}
	if got != want {
		return errors.New("unexpected schema")
	}
	return nil
}
