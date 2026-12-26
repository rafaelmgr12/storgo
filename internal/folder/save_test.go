package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

type destTest struct {
	*Dest
	t       *testing.T
	data    string
	dir     string
	objects *store.ObjectStore
	remote  Remote
}

func newDestTest(t *testing.T) *destTest {
	t.Helper()
	data := t.TempDir()
	d := &destTest{t: t, data: data, dir: t.TempDir(), objects: store.NewObjectStore(filepath.Join(data, "storage"))}
	d.reopen()
	t.Cleanup(func() { d.Close() })
	return d
}

func (d *destTest) reopen() {
	d.t.Helper()
	if d.Dest != nil {
		d.Close()
	}
	dest, err := OpenDest(d.t.Context(), d.data, d.dir, d.objects, d.remote, slog.New(slog.DiscardHandler))
	if err != nil {
		d.t.Fatal(err)
	}
	d.Dest = dest
}

func (d *destTest) entry(name string, revision int64, content string) Entry {
	d.t.Helper()
	id, err := d.objects.Put(strings.NewReader(content))
	if err != nil {
		d.t.Fatal(err)
	}
	return Entry{Path: name, Revision: revision, ObjectID: id, Size: int64(len(content))}
}

// deliver recovers and saves e as one cycle would.
func (d *destTest) deliver(e Entry) (result, error) {
	d.t.Helper()
	root, err := d.state.openRoot()
	if err != nil {
		d.t.Fatal(err)
	}
	defer root.Close()
	if err := d.recover(d.t.Context(), root); err != nil {
		return result{}, err
	}
	return d.save(d.t.Context(), root, e, d.row(e.Path).DeliveredID)
}

func (d *destTest) want(e Entry, outcome, reason string) {
	d.t.Helper()
	r, err := d.deliver(e)
	if err != nil || r != (result{outcome, reason}) {
		d.t.Fatalf("saving %s revision %d = %+v, %v, want %s %q", e.Path, e.Revision, r, err, outcome, reason)
	}
}

func (d *destTest) row(name string) folderdb.DestFile {
	d.t.Helper()
	row, err := d.state.queries.GetDestFile(d.t.Context(), name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		d.t.Fatal(err)
	}
	return row
}

func (d *destTest) path(name string) string { return filepath.Join(d.dir, filepath.FromSlash(name)) }

func (d *destTest) write(name, content string) {
	d.t.Helper()
	if err := os.WriteFile(d.path(name), []byte(content), 0600); err != nil {
		d.t.Fatal(err)
	}
}

// wantFiles compares every file of the folder, staging included, except the ID.
func (d *destTest) wantFiles(want map[string]string) {
	d.t.Helper()
	got := make(map[string]string)
	err := filepath.WalkDir(d.dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || p == d.path(".storgo/id") {
			return err
		}
		content, err := os.ReadFile(p)
		name, _ := filepath.Rel(d.dir, p)
		got[filepath.ToSlash(name)] = string(content)
		return err
	})
	if err != nil {
		d.t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		d.t.Errorf("files = %q, want %q", got, want)
	}
}

// at runs fn once, the first time that a save reaches point.
func (d *destTest) at(point string, fn func()) {
	d.step = func(p string) {
		if p == point && fn != nil {
			run := fn
			fn = nil
			run()
		}
	}
}

func TestSaveCreatesAndUpdatesFile(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("docs/deep/a.txt", 1, "one"), OutcomeSaved, "")
	d.wantFiles(map[string]string{"docs/deep/a.txt": "one"})
	if info, err := os.Stat(d.path("docs/deep/a.txt")); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("new file = %v, %v, want mode 0600", info, err)
	}
	if err := os.Chmod(d.path("docs/deep/a.txt"), 0640); err != nil {
		t.Fatal(err)
	}
	e := d.entry("docs/deep/a.txt", 2, "two")
	d.want(e, OutcomeSaved, "")
	d.wantFiles(map[string]string{"docs/deep/a.txt": "two"})
	if info, err := os.Stat(d.path("docs/deep/a.txt")); err != nil || info.Mode().Perm() != 0640 {
		t.Errorf("replaced file = %v, %v, want the old mode 0640", info, err)
	}
	if row := d.row(e.Path); row.DeliveredID != e.ObjectID || row.Revision != 2 || !row.ReceiptPending {
		t.Errorf("row = %+v, want revision 2 delivered with a pending receipt", row)
	}
}

func TestSaveAcceptsFileThatAlreadyHasTheNewContent(t *testing.T) {
	d := newDestTest(t)
	d.write("a", "same")
	d.want(d.entry("a", 1, "same"), OutcomeSaved, "")
	d.wantFiles(map[string]string{"a": "same"})
}

func TestDeliveredFileIsNotLinkedToTheObject(t *testing.T) {
	d := newDestTest(t)
	e := d.entry("a", 1, "one")
	d.want(e, OutcomeSaved, "")
	d.write("a", "edited in place")
	if err := d.objects.Verify(e.ObjectID); err != nil {
		t.Errorf("editing the delivered file changed the object: %v", err)
	}
}

func TestSaveKeepsBothVersionsOnce(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("report.pdf", 1, "one"), OutcomeSaved, "")
	d.write("report.pdf", "local")
	for range 2 {
		d.want(d.entry("report.pdf", 2, "two"), OutcomeConflict, "")
		d.wantFiles(map[string]string{"report.pdf": "local", "report.storgo-conflict-r2.pdf": "two"})
		d.reopen()
	}

	// The user picks A's version. Later revisions replace it normally.
	if err := os.Rename(d.path("report.storgo-conflict-r2.pdf"), d.path("report.pdf")); err != nil {
		t.Fatal(err)
	}
	d.want(d.entry("report.pdf", 3, "three"), OutcomeSaved, "")
	d.wantFiles(map[string]string{"report.pdf": "three"})
}

func TestSaveNeverReplacesOccupiedConflictName(t *testing.T) {
	d := newDestTest(t)
	d.write("a.txt", "local")
	d.write("a.storgo-conflict-r1.txt", "mine")
	d.want(d.entry("a.txt", 1, "remote"), OutcomeBlocked, reasonNameTaken)
	d.wantFiles(map[string]string{"a.txt": "local", "a.storgo-conflict-r1.txt": "mine"})
	if row := d.row("a.txt"); row.DeliveredID != "" {
		t.Errorf("a blocked file counts as delivered: %+v", row)
	}
}

func TestSaveKeepsEditMadeBeforeTheSwap(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("report.pdf", 1, "one"), OutcomeSaved, "")
	d.at("compared", func() { d.write("report.pdf", "late edit") })
	d.want(d.entry("report.pdf", 2, "two"), OutcomeConflict, "")
	d.wantFiles(map[string]string{
		"report.pdf": "two", "report.storgo-local-r2-" + idOf("late edit")[:8] + ".pdf": "late edit",
	})
	d.step = func(string) {}
	d.want(d.entry("report.pdf", 3, "three"), OutcomeSaved, "")
}

func TestSaveComparesAgainWhenTheNameChanges(t *testing.T) {
	t.Run("file appears before the link", func(t *testing.T) {
		d := newDestTest(t)
		d.at("compared", func() { d.write("a", "local") })
		d.want(d.entry("a", 1, "one"), OutcomeConflict, "")
		d.wantFiles(map[string]string{"a": "local", "a.storgo-conflict-r1": "one"})
	})
	t.Run("file disappears before the swap", func(t *testing.T) {
		d := newDestTest(t)
		d.want(d.entry("a", 1, "one"), OutcomeSaved, "")
		d.at("compared", func() { os.Remove(d.path("a")) })
		d.want(d.entry("a", 2, "two"), OutcomeSaved, "")
		d.wantFiles(map[string]string{"a": "two"})
	})
	t.Run("directory appears before the swap", func(t *testing.T) {
		d := newDestTest(t)
		d.want(d.entry("a", 1, "one"), OutcomeSaved, "")
		d.at("compared", func() {
			os.Remove(d.path("a"))
			os.Mkdir(d.path("a"), 0700)
			d.write("a/inside", "kept")
		})
		d.want(d.entry("a", 2, "two"), OutcomeBlocked, reasonPath)
		d.wantFiles(map[string]string{"a/inside": "kept"})
	})
	t.Run("name keeps changing", func(t *testing.T) {
		d := newDestTest(t)
		d.want(d.entry("a", 1, "one"), OutcomeSaved, "")
		exists, compares := true, 0
		d.step = func(point string) {
			if point != "compared" {
				return
			}
			compares++
			if exists {
				os.Remove(d.path("a"))
			} else {
				d.write("a", "one")
			}
			exists = !exists
		}
		d.want(d.entry("a", 2, "two"), OutcomeBlocked, reasonBusy)
		if compares != maxCompares {
			t.Errorf("compared %d times, want %d", compares, maxCompares)
		}
	})
}

func TestSaveBlocksUnsafeDestination(t *testing.T) {
	outside := t.TempDir()
	for name, prepare := range map[string]func(d *destTest){
		"symlink outside as parent": func(d *destTest) { os.Symlink(outside, d.path("docs")) },
		"symlink inside as parent":  func(d *destTest) { os.Mkdir(d.path("real"), 0700); os.Symlink("real", d.path("docs")) },
		"file as parent":            func(d *destTest) { d.write("docs", "file") },
		"directory as file":         func(d *destTest) { os.MkdirAll(d.path("docs/a"), 0700) },
		"symlink as file": func(d *destTest) {
			os.Mkdir(d.path("docs"), 0700)
			os.Symlink(filepath.Join(outside, "a"), d.path("docs/a"))
		},
		"named pipe as file": func(d *destTest) {
			os.Mkdir(d.path("docs"), 0700)
			syscall.Mkfifo(d.path("docs/a"), 0600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDestTest(t)
			prepare(d)
			d.want(d.entry("docs/a", 1, "one"), OutcomeBlocked, reasonPath)
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Errorf("outside folder has %v, %v, want nothing", entries, err)
			}
		})
	}
}

func TestSaveBlocksReplacedParentAfterDelivery(t *testing.T) {
	d := newDestTest(t)
	outside := t.TempDir()
	d.want(d.entry("docs/a", 1, "one"), OutcomeSaved, "")
	if err := os.WriteFile(filepath.Join(outside, "a"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	d.at("compared", func() {
		os.RemoveAll(d.path("docs"))
		os.Symlink(outside, d.path("docs"))
	})
	if r, err := d.deliver(d.entry("docs/a", 2, "two")); err != nil || r.outcome != OutcomeBlocked {
		t.Errorf("saving through a new symlink = %+v, %v, want blocked", r, err)
	}
	if got, err := os.ReadFile(filepath.Join(outside, "a")); err != nil || string(got) != "one" {
		t.Errorf("outside file = %q, %v, want it unchanged", got, err)
	}
}

func TestSaveBlocksDamagedObject(t *testing.T) {
	d := newDestTest(t)
	e := d.entry("a", 1, "one")
	for name, change := range map[string]func(e *Entry){
		"missing": func(e *Entry) { e.ObjectID = idOf("missing") },
		"larger":  func(e *Entry) { e.Size-- },
		"smaller": func(e *Entry) { e.Size++ },
		"corrupted": func(e *Entry) {
			os.WriteFile(filepath.Join(d.data, "storage/objects", e.ObjectID[:2], e.ObjectID), []byte("two"), 0600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := e
			if name == "corrupted" {
				bad = d.entry("a", 1, "original")
				bad.Size = 3
			}
			change(&bad)
			d.want(bad, OutcomeBlocked, reasonObject)
			d.wantFiles(map[string]string{})
		})
	}
}

func TestSaveReportsReadOnlyFolderUntilItIsWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not limit root")
	}
	d := newDestTest(t)
	d.want(d.entry("docs/a", 1, "one"), OutcomeSaved, "")
	if err := os.Chmod(d.path("docs"), 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(d.path("docs"), 0700) })
	e := d.entry("docs/a", 2, "two")
	d.want(e, OutcomeBlocked, reasonPermission)
	d.wantFiles(map[string]string{"docs/a": "one"})
	if err := os.Chmod(d.path("docs"), 0700); err != nil {
		t.Fatal(err)
	}
	d.want(e, OutcomeSaved, "")
	d.wantFiles(map[string]string{"docs/a": "two"})
}

func TestReceiptIsPendingOnlyWhenTheResultChanges(t *testing.T) {
	d := newDestTest(t)
	e := d.entry("a", 1, "one")
	for i, step := range []struct {
		r    result
		want bool
	}{
		{result{OutcomeBlocked, reasonIO}, true},
		{result{OutcomeBlocked, reasonIO}, false},
		{result{OutcomeBlocked, reasonPermission}, true},
		{result{OutcomeSaved, ""}, true},
	} {
		if err := d.commit(t.Context(), e, step.r); err != nil {
			t.Fatal(err)
		}
		if got := d.row("a").ReceiptPending; got != step.want {
			t.Errorf("step %d: receipt pending = %v, want %v", i, got, step.want)
		}
		if _, err := d.state.db.Exec("UPDATE dest_files SET receipt_pending=0"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReasonOf(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{syscall.ENOSPC, reasonDiskFull},
		{syscall.EDQUOT, reasonDiskFull},
		{syscall.EACCES, reasonPermission},
		{syscall.EROFS, reasonPermission},
		{syscall.ENAMETOOLONG, reasonPath},
		{errNotDirectory, reasonPath},
		{errSwapUnsupported, reasonNoSwap},
		{swapError(syscall.EXDEV), reasonNoSwap},
		{ErrObject, reasonObject},
		{errBusy, reasonBusy},
		{syscall.EIO, reasonIO},
	} {
		if got := reasonOf(&fs.PathError{Op: "open", Path: "a", Err: tt.err}); got != tt.want {
			t.Errorf("reasonOf(%v) = %q, want %q", tt.err, got, tt.want)
		}
		if r := (Receipt{FolderID: newID(), Path: "a", Revision: 1, ObjectID: newID(), Outcome: OutcomeBlocked, Reason: tt.want}); !r.valid() {
			t.Errorf("the source rejects reason %q", tt.want)
		}
	}
}

func TestBesidePath(t *testing.T) {
	long := strings.Repeat("n", 250) + ".pdf"
	for _, tt := range []struct{ path, want string }{
		{"report.pdf", "report-M.pdf"},
		{"docs/v1.2/report", "docs/v1.2/report-M"},
		{"docs/archive.tar.gz", "docs/archive.tar-M.gz"},
		{".env", ".env-M"},
		{".env.local", ".env-M.local"},
		{long, ""},
	} {
		got, err := besidePath(tt.path, "-M")
		if got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("besidePath(%q) = %q, %v, want %q", tt.path, got, err, tt.want)
		}
	}
}

func TestCanceledStagingLeavesNoOutcome(t *testing.T) {
	d := newDestTest(t)
	e := d.entry("a", 1, "one")
	root, err := d.state.openRoot()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.save(ctx, root, e, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("save error = %v, want %v", err, context.Canceled)
	}
	if row := d.row("a"); row.Outcome != "" {
		t.Errorf("row after cancellation = %+v, want none", row)
	}
	d.wantFiles(map[string]string{})
}
