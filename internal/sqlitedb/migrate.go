package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"strings"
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

	// Replay against an empty database to detect schema drift both before
	// and after upgrading. No user data is copied into the reference.
	reference, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer reference.Close()
	reference.SetMaxOpenConns(1)
	for i, path := range paths {
		if !strings.HasPrefix(path, fmt.Sprintf("migrations/%04d_", i+1)) {
			return fmt.Errorf("expected migration %04d, found %s", i+1, path)
		}
		if i == version {
			if err := checkSchema(ctx, tx, reference); err != nil {
				return err
			}
		}
		body, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		if _, err := reference.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("validate %s: %w", path, err)
		}
		if i >= version {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return fmt.Errorf("apply %s: %w", path, err)
			}
		}
	}
	if err := checkSchema(ctx, tx, reference); err != nil {
		return err
	}
	if version < len(paths) {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", len(paths))); err != nil {
			return err
		}
	}
	return tx.Commit()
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
