package sqlitedb

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// The listing still contains the second file when the read fails.
// golang-migrate allows a missing direction and skips Run in that case.
type missingStep struct{ fs.FS }

func (m missingStep) ReadFile(name string) ([]byte, error) {
	if name == "migrations/0002_seed.sql" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return fs.ReadFile(m.FS, name)
}

func TestMissingBodyCannotAdvanceVersion(t *testing.T) {
	files := fstest.MapFS{
		"migrations/0001_items.sql": {Data: []byte("CREATE TABLE items (id INTEGER PRIMARY KEY)")},
		"migrations/0002_seed.sql":  {Data: []byte("INSERT INTO items VALUES (7)")},
	}
	path := filepath.Join(t.TempDir(), "test.db")
	db := openFixture(t, path)
	err := Migrate(t.Context(), db, missingStep{files})
	if err == nil || !strings.Contains(err.Error(), "0002_seed.sql") {
		t.Fatalf("missing step = %v, want the original path", err)
	}
	if got := readSnapshot(t, path, "SELECT ''"); got.version != 0 || got.schema != "[]" {
		t.Fatalf("after missing step = %+v, want an empty database at version 0", got)
	}

	const rows = "SELECT json_group_array(id) FROM items"
	for _, attempt := range []string{"retry", "reopen"} {
		if err := Migrate(t.Context(), openFixture(t, path), files); err != nil {
			t.Fatalf("%s: %v", attempt, err)
		}
		got := readSnapshot(t, path, rows)
		if got.version != 2 || got.rows != "[7]" || got.schema != `["CREATE TABLE items (id INTEGER PRIMARY KEY)"]` {
			t.Fatalf("%s = %+v, want just the original table and one row at version 2", attempt, got)
		}
	}
}
