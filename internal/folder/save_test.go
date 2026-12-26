package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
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
	dest, err := OpenDest(d.t.Context(), d.data, d.dir, d.objects)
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

// deliver saves e as one cycle would.
func (d *destTest) deliver(e Entry) (result, error) {
	d.t.Helper()
	root, err := d.state.openRoot()
	if err != nil {
		d.t.Fatal(err)
	}
	defer root.Close()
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

func TestSaveCreatesFileOnce(t *testing.T) {
	d := newDestTest(t)
	e := d.entry("docs/deep/a.txt", 1, "one")
	d.want(e, OutcomeSaved, "")
	d.wantFiles(map[string]string{"docs/deep/a.txt": "one"})
	if info, err := os.Stat(d.path("docs/deep/a.txt")); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("new file = %v, %v, want mode 0600", info, err)
	}
	d.want(d.entry("docs/deep/a.txt", 2, "two"), OutcomeBlocked, reasonNameTaken)
	d.wantFiles(map[string]string{"docs/deep/a.txt": "one"})
	if row := d.row(e.Path); row.DeliveredID != e.ObjectID || row.Revision != 2 || !row.ReceiptPending {
		t.Errorf("row = %+v, want revision 2 blocked after revision 1 with a pending receipt", row)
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
		{errObject, reasonObject},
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
