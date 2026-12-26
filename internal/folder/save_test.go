package folder

import (
	"database/sql"
	"errors"
	"io/fs"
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

func (d *destTest) row(name string) folderdb.DestFile {
	d.t.Helper()
	row, err := d.state.queries.GetDestFile(d.t.Context(), name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		d.t.Fatal(err)
	}
	return row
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
