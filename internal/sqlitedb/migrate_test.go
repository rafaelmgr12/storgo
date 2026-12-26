package sqlitedb

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestMigrationUpgradeAndRollback(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	files := fstest.MapFS{
		"migrations/0001_base.sql": {Data: []byte("CREATE TABLE items (value INTEGER CHECK(value=1));")},
	}
	if err := Migrate(t.Context(), db, files); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO items VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	files["migrations/0002_index.sql"] = &fstest.MapFile{Data: []byte("CREATE INDEX extra ON items(value);")}
	// Valid on an empty database, but fails the constraint on the existing row.
	files["migrations/0003_invalid.sql"] = &fstest.MapFile{Data: []byte("UPDATE items SET value=2;")}
	check := func(version, indexes int) {
		t.Helper()
		var v, n int
		if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != version {
			t.Fatal(v, err)
		}
		if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='extra'").Scan(&n); err != nil || n != indexes {
			t.Fatal(n, err)
		}
		var nRows int
		if err := db.QueryRow("SELECT count(*) FROM items WHERE value=1").Scan(&nRows); err != nil || nRows != 1 {
			t.Fatal(nRows, err)
		}
	}
	if err := Migrate(t.Context(), db, files); err == nil || !strings.Contains(err.Error(), "apply migrations/0003") {
		t.Fatal(err)
	}
	check(1, 0)
	delete(files, "migrations/0003_invalid.sql")
	for i := 0; i < 2; i++ {
		if err := Migrate(t.Context(), db, files); err != nil {
			t.Fatal(err)
		}
		check(2, 1)
	}
	delete(files, "migrations/0002_index.sql")
	if err := Migrate(t.Context(), db, files); err == nil {
		t.Fatal("accepted a newer schema")
	}
	check(2, 1)
}
