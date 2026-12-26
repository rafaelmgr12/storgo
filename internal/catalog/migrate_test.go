package catalog

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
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

func TestRejectMigrationGapAndSchemaDrift(t *testing.T) {
	c := open(t, t.TempDir(), 0)
	files := fstest.MapFS{"migrations/0002_skip.sql": {Data: []byte("SELECT 1;")}}
	if err := sqlitedb.Migrate(ctx, c.db, files); err == nil {
		t.Fatal("missing first migration")
	}
	if _, err := c.db.Exec("DROP INDEX listed_objects; CREATE INDEX listed_objects ON shared_objects(object_id);"); err != nil {
		t.Fatal(err)
	}
	if err := sqlitedb.Migrate(ctx, c.db, migrations); err == nil {
		t.Fatal("accepted a modified index")
	}
}
