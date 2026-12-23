package catalog

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rafaelmgr12/storgo/internal/store"
)

// The original publisher stored this exact DDL with user_version=1.
// Keep the fixture independent of the migration directory.
func TestOpenOriginalCatalog(t *testing.T) {
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const original = `CREATE TABLE shared_objects (
 object_id TEXT PRIMARY KEY COLLATE BINARY
   CHECK(length(object_id)=64 AND object_id NOT GLOB '*[^0-9a-f]*'),
 available INTEGER NOT NULL CHECK(available IN (0,1))
) WITHOUT ROWID;
CREATE INDEX listed_objects ON shared_objects(available,object_id);
PRAGMA user_version=1;`
	if _, err := db.Exec(original); err != nil {
		t.Fatal(err)
	}
	objects := store.NewObjectStore(filepath.Join(root, "storage"))
	id, err := objects.Put(strings.NewReader("existing selection"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO shared_objects VALUES (?, 1)", id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	c := open(t, root, 0)
	if ids, _ := scan(t, c); !slices.Equal(ids, []string{id}) {
		t.Fatal(ids)
	}
}

func TestMigrationUpgradeAndRollback(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	files := fstest.MapFS{
		"migrations/0001_base.sql": {Data: []byte("CREATE TABLE items (value INTEGER CHECK(value=1));")},
	}
	if err := migrate(ctx, db, files); err != nil {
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
	if err := migrate(ctx, db, files); err == nil || !strings.Contains(err.Error(), "apply migrations/0003") {
		t.Fatal(err)
	}
	check(1, 0)
	delete(files, "migrations/0003_invalid.sql")
	for i := 0; i < 2; i++ {
		if err := migrate(ctx, db, files); err != nil {
			t.Fatal(err)
		}
		check(2, 1)
	}
	delete(files, "migrations/0002_index.sql")
	if err := migrate(ctx, db, files); err == nil {
		t.Fatal("accepted a newer schema")
	}
	check(2, 1)
}

func TestRejectMigrationGapAndSchemaDrift(t *testing.T) {
	c := open(t, t.TempDir(), 0)
	files := fstest.MapFS{"migrations/0002_skip.sql": {Data: []byte("SELECT 1;")}}
	if err := migrate(ctx, c.db, files); err == nil {
		t.Fatal("missing first migration")
	}
	if _, err := c.db.Exec("DROP INDEX listed_objects; CREATE INDEX listed_objects ON shared_objects(object_id);"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, c.db, migrations); err == nil {
		t.Fatal("accepted a modified index")
	}
}
