package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

// Pin the shipped files so a later migration cannot change these fixtures.
func history(t *testing.T, owner string, names ...string) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range names {
		body, err := os.ReadFile(filepath.Join("..", owner, "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		files["migrations/"+name] = &fstest.MapFile{Data: body}
	}
	return files
}

func openFixture(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func seedVersionOne(t *testing.T, path string, files fs.FS, statements string) {
	t.Helper()
	db := openFixture(t, path)
	if err := Migrate(t.Context(), db, files); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(statements); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

type snapshot struct {
	version int
	schema  string
	rows    string
}

// Read through a new connection so a rollback must survive a restart.
func readSnapshot(t *testing.T, path, rows string) snapshot {
	t.Helper()
	db := openFixture(t, path)
	defer db.Close()
	var s snapshot
	if err := db.QueryRow("PRAGMA user_version").Scan(&s.version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT json_group_array(sql ORDER BY type, name) FROM sqlite_schema").Scan(&s.schema); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(rows).Scan(&s.rows); err != nil {
		t.Fatal(err)
	}
	return s
}

const (
	sourceRows = `INSERT INTO binding VALUES(1,'source',hex(zeroblob(32)),hex(zeroblob(32)),'');
		INSERT INTO source_files VALUES('a',3,hex(zeroblob(32)),5,10,1,'');
		INSERT INTO source_revisions VALUES('a',3,hex(zeroblob(32)),'saved','',100);`
	destRows = `INSERT INTO binding VALUES(1,'dest',hex(zeroblob(32)),hex(zeroblob(32)),'');
		INSERT INTO dest_files VALUES('a',3,hex(zeroblob(32)),hex(zeroblob(32)),'saved','',1);`
	sourceQuery = `SELECT json_array(role,root_id,folder_id,seen_folder_id,path,revision,object_id,size,mtime_ns,listed,problem,outcome,reason,confirmed_at)
		FROM binding CROSS JOIN source_files JOIN source_revisions USING(path,revision,object_id)`
	destQuery = `SELECT json_array(role,root_id,folder_id,seen_folder_id,path,revision,object_id,delivered_id,outcome,reason,receipt_pending)
		FROM binding CROSS JOIN dest_files`
)

func TestIndependentMigrationHistories(t *testing.T) {
	catalog := history(t, "catalog", "0001_shared_objects.sql")
	folder := history(t, "folder", "0001_folder.sql")
	upgrade := history(t, "folder", "0001_folder.sql", "0002_receipt_node.sql")
	dir := t.TempDir()
	cat := filepath.Join(dir, "catalog.db")
	seedVersionOne(t, cat, catalog, "INSERT INTO shared_objects VALUES(hex(zeroblob(32)),1)")
	const selected = "SELECT json_array(object_id,available) FROM shared_objects"
	original := readSnapshot(t, cat, selected)
	fresh := filepath.Join(dir, "fresh.db")
	if err := Migrate(t.Context(), openFixture(t, fresh), upgrade); err != nil {
		t.Fatal(err)
	}
	schema := readSnapshot(t, fresh, "SELECT ''").schema
	if err := Migrate(t.Context(), openFixture(t, cat), folder); err == nil {
		t.Fatal("accepted folder SQL on a version 1 catalog")
	}

	for _, tt := range []struct{ role, rows, query string }{
		{"source", sourceRows, sourceQuery},
		{"dest", destRows, destQuery},
	} {
		t.Run(tt.role, func(t *testing.T) {
			path := filepath.Join(dir, tt.role+".db")
			seedVersionOne(t, path, folder, tt.rows)
			before := readSnapshot(t, path, tt.query)
			db := openFixture(t, path)
			if err := Migrate(t.Context(), db, catalog); err == nil {
				t.Fatal("accepted catalog SQL on a version 1 folder")
			}
			if got := readSnapshot(t, path, tt.query); got != before || got.version != 1 {
				t.Fatalf("foreign history changed the folder: %+v", got)
			}
			if err := Migrate(t.Context(), db, upgrade); err != nil {
				t.Fatal(err)
			}
			var sender string
			if err := db.QueryRow("SELECT receipts_from FROM binding").Scan(&sender); err != nil || sender != "" {
				t.Fatalf("receipts_from = %q, %v, want empty", sender, err)
			}
			want := snapshot{version: 2, schema: schema, rows: before.rows}
			if got := readSnapshot(t, path, tt.query); got != want {
				t.Errorf("upgraded = %+v, want %+v", got, want)
			}
		})
	}
	if got := readSnapshot(t, cat, selected); got != original || got.version != 1 {
		t.Errorf("catalog changed: %+v, want %+v", got, original)
	}
}

// Reading step 3 occurs after step 2 ran on disk but before the batch commits.
type interruptHistory struct {
	fs.FS
	interrupt func()
}

func (h interruptHistory) ReadFile(name string) ([]byte, error) {
	if name == "migrations/0003_fail.sql" {
		h.interrupt()
	}
	return fs.ReadFile(h.FS, name)
}

func TestFolderBatchRollbackAndRetry(t *testing.T) {
	files := history(t, "folder", "0001_folder.sql", "0002_receipt_node.sql")
	// This passes replay on an empty binding and violates the live role check.
	files["migrations/0003_fail.sql"] = &fstest.MapFile{Data: []byte("UPDATE binding SET role='invalid'")}
	const child = "STORGO_TEST_UPGRADE_DB"
	if path := os.Getenv(child); path != "" {
		stop := func() {
			if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			select {}
		}
		t.Fatal(Migrate(t.Context(), openFixture(t, path), interruptHistory{files, stop}))
	}

	for _, cause := range []string{"constraint", "cancel", "crash"} {
		t.Run(cause, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "folder.db")
			seedVersionOne(t, path, history(t, "folder", "0001_folder.sql"), sourceRows)
			before := readSnapshot(t, path, sourceQuery)
			switch cause {
			case "crash":
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFolderBatchRollbackAndRetry$")
				cmd.Env = append(os.Environ(), child+"="+path)
				out, err := cmd.CombinedOutput()
				var exit *exec.ExitError
				if ctx.Err() != nil || !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("expected child to die before commit: %v, %s", err, out)
				}
			case "cancel":
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if err := Migrate(ctx, openFixture(t, path), interruptHistory{files, cancel}); !errors.Is(err, context.Canceled) {
					t.Fatalf("upgrade = %v, want cancellation", err)
				}
			case "constraint":
				if err := Migrate(t.Context(), openFixture(t, path), files); err == nil {
					t.Fatal("committed an invalid binding")
				}
			}
			if got := readSnapshot(t, path, sourceQuery); got != before || got.version != 1 {
				t.Fatalf("after interruption = %+v, want %+v", got, before)
			}
			retry := history(t, "folder", "0001_folder.sql", "0002_receipt_node.sql")
			if err := Migrate(t.Context(), openFixture(t, path), retry); err != nil {
				t.Fatal(err)
			}
			if got := readSnapshot(t, path, sourceQuery); got.version != 2 || got.rows != before.rows {
				t.Errorf("retry = %+v, want version 2 with %s", got, before.rows)
			}
		})
	}
}
