package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
)

// Check stopped nodes without creating a missing database.
func checkDatabase(t *testing.T, path string, version int, query, want string) {
	t.Helper()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got int
	if err := db.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != version {
		t.Fatalf("%s version = %d, %v, want %d", path, got, err, version)
	}
	var value string
	if err := db.QueryRow(query).Scan(&value); err != nil || value != want {
		t.Fatalf("%s: %s = %q, %v, want %q", path, query, value, err, want)
	}
}

func rejectFolderVersion(t *testing.T, bin, root string, version int, options ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "serve")
	cmd.Env = append(os.Environ(), "STORGO_DATA_DIR="+root, "STORGO_HTTP_ADDR=127.0.0.1:0", "STORGO_P2P_ADDR=127.0.0.1:0")
	cmd.Env = append(cmd.Env, options...)
	out, err := cmd.CombinedOutput()
	want := fmt.Sprintf("unsupported schema (version %d)", version)
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 ||
		!strings.Contains(string(out), want) || bytes.Contains(out, []byte("listening on")) {
		t.Fatalf("startup = %v, %s, want %q before serving", err, out, want)
	}
}

func (p *folderPair) destOptions() []string {
	return []string{"STORGO_SYNC_DEST=" + p.dirB, "STORGO_SYNC_FROM=" + p.a.peer, "STORGO_SYNC_FROM_ID=" + p.idA}
}

// Run one cycle against the running source, then stop both nodes before
// checking their databases or changing binaries.
func (p *folderPair) upgradeCycle(bin, folderID, state string) folder.Status {
	p.t.Helper()
	t := p.t
	finished := func(s folder.Status) bool { return s.ScannedAt != nil }
	p.b = startWithOptions(t, bin, p.rootB, io.Discard, p.destOptions()...)
	b := p.waitFor(p.b, "a cycle", finished)
	if b.FolderID != folderID || b.LastError != "" || !b.AllSaved || len(b.Files) != 1 || b.Files[0].Revision != 1 {
		t.Fatalf("destination = %+v, want a complete cycle with revision 1", b)
	}
	a := p.waitFor(p.a, "source status", finished)
	if a.FolderID != folderID || a.AllSaved != (state == "saved") || len(a.Files) != 1 ||
		a.Files[0].State != state || a.Files[0].Revision != 1 || a.Files[0].Path != "a" {
		t.Fatalf("source = %+v, want revision 1 %s", a, state)
	}
	p.b.stop(t)
	p.a.stop(t)
	wantFolder(t, p.dirB, map[string][]byte{"a": []byte("one")})
	return a
}

func TestFolderUpgradeCompatibility(t *testing.T) {
	old, candidate := os.Getenv("STORGO_FOLDER_V1_BIN"), os.Getenv("STORGO_CANDIDATE_BIN")
	if old == "" {
		t.Skip("set STORGO_FOLDER_V1_BIN to the ff56765 binary and STORGO_CANDIDATE_BIN to the new binary")
	}
	if candidate == "" {
		t.Fatal("STORGO_CANDIDATE_BIN is required")
	}
	for _, first := range []string{"source", "destination"} {
		t.Run(first+" first", func(t *testing.T) {
			p := newFolderPair(t)
			data := []byte("selected separately")
			selected := fmt.Sprintf("%x", sha256.Sum256(data))
			write(t, p.dirA, "a", []byte("one"))
			source := []string{"STORGO_PUBLISH_CATALOG=true", "STORGO_SYNC_SOURCE=" + p.dirA, "STORGO_SYNC_TO_ID=" + p.idB}
			finished := func(s folder.Status) bool { return s.ScannedAt != nil }
			startA := func(bin string) folder.Status {
				t.Helper()
				p.a = startWithOptions(t, bin, p.rootA, io.Discard, source...)
				return p.waitFor(p.a, "a scan", finished)
			}
			folderID := startA(old).FolderID
			if folderID == "" {
				t.Fatal("missing source folder ID")
			}
			p.a.request(t, "POST", "/objects", data, 201)
			p.a.request(t, "PUT", "/catalog/"+selected, nil, 200)
			check := func(a, b int) {
				t.Helper()
				const binding = "SELECT folder_id FROM binding"
				checkDatabase(t, filepath.Join(p.rootA, "folder.db"), a, binding, folderID)
				checkDatabase(t, filepath.Join(p.rootB, "folder.db"), b, binding, folderID)
				checkDatabase(t, filepath.Join(p.rootA, "catalog.db"), 1,
					"SELECT group_concat(object_id || ':' || available) FROM shared_objects", selected+":1")
				if _, err := os.Stat(filepath.Join(p.rootB, "catalog.db")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("disabled catalog on B: %v, want no database", err)
				}
			}

			p.upgradeCycle(old, folderID, "saved")
			check(1, 1)
			path := filepath.Join(p.dirB, "a")
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if first == "source" {
				startA(candidate)
				// The old destination skips the revision it already acknowledged.
				p.upgradeCycle(old, folderID, "waiting")
				check(2, 1)
			} else {
				startA(old)
				p.upgradeCycle(candidate, folderID, "saved")
				check(1, 2)
			}
			if st := startA(candidate); st.AllSaved || st.Counts["waiting"] != 1 {
				t.Fatalf("upgraded source = %+v, want revision 1 waiting for B", st)
			}
			p.upgradeCycle(candidate, folderID, "saved")
			check(2, 2)
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("delivered file changed: %v -> %v, %v", before, after, err)
			}

			rejectFolderVersion(t, old, p.rootA, 2, source...)
			rejectFolderVersion(t, old, p.rootB, 2, p.destOptions()...)
			check(2, 2)
			db := filepath.Join(p.rootA, "folder.db")
			original, err := os.ReadFile(db)
			if err != nil {
				t.Fatal(err)
			}
			publisher := startWithOptions(t, old, p.rootA, io.Discard, "STORGO_PUBLISH_CATALOG=true")
			if got := publisher.request(t, "GET", "/objects/"+selected, nil, 200); !bytes.Equal(got, data) {
				t.Error("rollback changed the selected object")
			}
			publisher.stop(t)
			if got, err := os.ReadFile(db); err != nil || !bytes.Equal(got, original) {
				t.Fatalf("disabled sync changed folder.db: %v", err)
			}
			check(2, 2)
		})
	}
}

// The catalog commits before the node tries to open folder.db.
func TestUnsupportedFolderLeavesCatalogReadyForRetry(t *testing.T) {
	p := newFolderPair(t)
	p.startA()
	scanned := func(s folder.Status) bool { return s.ScannedAt != nil }
	id := p.waitFor(p.a, "a scan", scanned).FolderID
	p.a.stop(t)
	catalog := filepath.Join(p.rootA, "catalog.db")
	if _, err := os.Stat(catalog); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled publisher: %v, want no catalog", err)
	}
	path := filepath.Join(p.rootA, "folder.db")
	if err := os.Rename(path, path+".supported"); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	options := []string{"STORGO_TEST_AS_MAIN=1", "STORGO_PUBLISH_CATALOG=true",
		"STORGO_SYNC_SOURCE=" + p.dirA, "STORGO_SYNC_TO_ID=" + p.idB}
	rejectFolderVersion(t, os.Args[0], p.rootA, 99, options...)
	const empty = "SELECT count(*) FROM shared_objects"
	checkDatabase(t, catalog, 1, empty, "0")
	checkDatabase(t, path, 99, "SELECT count(*) FROM sqlite_schema", "0")

	if err := os.Rename(path, path+".failed"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".supported", path); err != nil {
		t.Fatal(err)
	}
	p.a = startWithOptions(t, os.Args[0], p.rootA, io.Discard, options...)
	if got := p.waitFor(p.a, "a scan on retry", scanned); got.FolderID != id || !got.AllSaved {
		t.Errorf("retry = %+v, want an empty folder with the original ID", got)
	}
	p.a.stop(t)
	checkDatabase(t, catalog, 1, empty, "0")
	checkDatabase(t, path, 2, "SELECT folder_id FROM binding", id)
}

// Both binaries support folder schema 2. Reopening with the previous runner
// must work even when the new runner created the databases.
func TestMigrationRunnerCompatibility(t *testing.T) {
	old, candidate := os.Getenv("STORGO_PREVIOUS_RUNNER_BIN"), os.Getenv("STORGO_CANDIDATE_BIN")
	if old == "" {
		t.Skip("set STORGO_PREVIOUS_RUNNER_BIN and STORGO_CANDIDATE_BIN")
	}
	if candidate == "" {
		t.Fatal("STORGO_CANDIDATE_BIN is required")
	}
	for _, tc := range []struct {
		name string
		bins []string
	}{
		{"existing files", []string{old, candidate, old}},
		{"new files", []string{candidate, old, candidate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFolderPair(t)
			write(t, p.dirA, "a", []byte("one"))
			data := []byte("catalog only")
			id := fmt.Sprintf("%x", sha256.Sum256(data))
			var folderID string
			var savedAt time.Time
			for i, bin := range tc.bins {
				p.a = startWithOptions(t, bin, p.rootA, io.Discard, "STORGO_PUBLISH_CATALOG=true",
					"STORGO_SYNC_SOURCE="+p.dirA, "STORGO_SYNC_TO_ID="+p.idB)
				a := p.waitFor(p.a, "a scan", func(st folder.Status) bool { return st.ScannedAt != nil })
				if i == 0 {
					folderID = a.FolderID
					p.a.request(t, "POST", "/objects", data, 201)
					p.a.request(t, "PUT", "/catalog/"+id, nil, 200)
				} else if !a.AllSaved || len(a.Files) != 1 || a.Files[0].SavedAt == nil || !a.Files[0].SavedAt.Equal(savedAt) {
					t.Fatalf("before restarting B, source = %+v, want receipt from %v", a, savedAt)
				}
				st := p.upgradeCycle(bin, folderID, "saved")
				at := st.Files[0].SavedAt
				if at == nil || at.IsZero() || i > 0 && !at.Equal(savedAt) {
					t.Fatalf("receipt after cycle %d = %v, want original confirmation", i+1, at)
				}
				savedAt = *at
				checkDatabase(t, filepath.Join(p.rootA, "catalog.db"), 1,
					"SELECT group_concat(object_id || ':' || available) FROM shared_objects", id+":1")
				checkDatabase(t, filepath.Join(p.rootB, "folder.db"), 2, "SELECT folder_id FROM binding", folderID)
				checkDatabase(t, filepath.Join(p.rootA, "folder.db"), 2,
					"SELECT folder_id || receipts_from FROM binding", folderID+p.idB)
			}
		})
	}
}
