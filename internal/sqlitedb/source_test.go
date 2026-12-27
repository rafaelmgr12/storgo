package sqlitedb

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestSourcePreservesEmbeddedSQL(t *testing.T) {
	const first = "migrations/0001_create.sql"
	const second = "migrations/0002_add.index.sql"
	files := fstest.MapFS{
		first:  {Data: []byte("CREATE TABLE items (v INTEGER);\n")},
		second: {Data: []byte("CREATE INDEX idx ON items(v);\n")},
	}
	src, err := migrationSource(files, []string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if v, err := src.First(); err != nil || v != 1 {
		t.Fatalf("first = %d, %v, want 1", v, err)
	}
	if v, err := src.Next(1); err != nil || v != 2 {
		t.Fatalf("next = %d, %v, want 2", v, err)
	}
	for i, name := range []string{first, second} {
		if got, err := readStep(src, i+1); err != nil || got != string(files[name].Data) {
			t.Errorf("step %d = %q, %v, want original %s", i+1, got, err, name)
		}
	}
	if _, _, err := src.ReadDown(2); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("down = %v, want no reverse migration", err)
	}
	delete(files, second)
	if _, err := readStep(src, 2); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing step = %v, want file not found", err)
	}
}

func TestRejectInvalidHistoryBeforeApplyingSQL(t *testing.T) {
	const first = "migrations/0001_base.sql"
	for _, name := range []string{"0001_duplicate.sql", "0003_gap.sql", "02_short.sql", "0002_bad\nname.sql"} {
		t.Run(name, func(t *testing.T) {
			files := fstest.MapFS{
				first:                {Data: []byte("CREATE TABLE items (v INTEGER)")},
				"migrations/" + name: {Data: []byte("SELECT 1")},
			}
			db := openFixture(t, filepath.Join(t.TempDir(), "test.db"))
			if err := Migrate(t.Context(), db, files); err == nil {
				t.Fatal("accepted an invalid migration history")
			}
			var count int
			if err := db.QueryRow("SELECT count(*) FROM sqlite_schema").Scan(&count); err != nil || count != 0 {
				t.Fatalf("schema objects = %d, %v, want none", count, err)
			}
		})
	}
}
