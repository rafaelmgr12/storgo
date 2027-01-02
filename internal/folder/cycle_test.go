package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

// fakeRemote serves entries whose content is their own text. Each hook can
// fail one call, or do nothing by returning nil.
type fakeRemote struct {
	d        *destTest
	folderID string
	pageSize int
	files    map[string]string // Object ID to content.
	entries  []Entry

	list    func(call int) error
	fetch   func(e Entry) error
	confirm func(r Receipt) error

	// unconfirmed names the entries whose receipts the source has lost. Without
	// it, the source is too old to answer.
	unconfirmed []string

	lists    []string
	fetches  []string
	receipts []Receipt
}

func newCycleTest(t *testing.T) (*destTest, *fakeRemote) {
	t.Helper()
	d := newDestTest(t)
	f := &fakeRemote{d: d, folderID: newID(), pageSize: PageSize, files: make(map[string]string)}
	d.remote, d.Dest.remote = f, f
	return d, f
}

// offer lists content as the given revision of name.
func (f *fakeRemote) offer(name string, revision int64, content string) {
	id := idOf(content)
	f.files[id] = content
	f.entries = slices.DeleteFunc(f.entries, func(e Entry) bool { return e.Path == name })
	f.entries = append(f.entries, Entry{name, revision, id, int64(len(content))})
	slices.SortFunc(f.entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
}

func (f *fakeRemote) List(_ context.Context, after string) (Page, error) {
	f.lists = append(f.lists, after)
	if f.list != nil {
		if err := f.list(len(f.lists)); err != nil {
			return Page{}, err
		}
	}
	p := Page{FolderID: f.folderID}
	for _, e := range f.entries {
		if e.Path > after {
			if len(p.Entries) == f.pageSize {
				p.Next = p.Entries[len(p.Entries)-1].Path
				break
			}
			p.Entries = append(p.Entries, e)
		}
	}
	return p, nil
}

func (f *fakeRemote) Unconfirmed(_ context.Context, after string) (Page, error) {
	if f.unconfirmed == nil {
		return Page{}, ErrUnavailable
	}
	p := Page{FolderID: f.folderID}
	for _, e := range f.entries {
		if e.Path > after && slices.Contains(f.unconfirmed, e.Path) {
			if len(p.Entries) == f.pageSize {
				p.Next = p.Entries[len(p.Entries)-1].Path
				break
			}
			p.Entries = append(p.Entries, e)
		}
	}
	return p, nil
}

func (f *fakeRemote) Fetch(_ context.Context, e Entry) error {
	f.fetches = append(f.fetches, e.Path)
	if f.fetch != nil {
		if err := f.fetch(e); err != nil {
			return err
		}
	}
	return f.d.objects.PutVerified(e.ObjectID, e.Size, strings.NewReader(f.files[e.ObjectID]))
}

func (f *fakeRemote) Confirm(_ context.Context, r Receipt) error {
	if f.confirm != nil {
		if err := f.confirm(r); err != nil {
			return err
		}
	}
	f.receipts = append(f.receipts, r)
	return nil
}

func (f *fakeRemote) wantReceipts(want ...string) {
	f.d.t.Helper()
	var got []string
	for _, r := range f.receipts {
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s r%d %s %s", r.Path, r.Revision, r.Outcome, r.Reason)))
		if r.FolderID != f.folderID {
			f.d.t.Errorf("receipt for folder %s, want %s", r.FolderID, f.folderID)
		}
	}
	if !slices.Equal(got, want) {
		f.d.t.Errorf("receipts = %q, want %q", got, want)
	}
	f.receipts = nil
}

func (d *destTest) wantCycle(outcome, first string) cycleSummary {
	d.t.Helper()
	s := d.cycle(d.t.Context())
	if s.outcome != outcome || s.first != first {
		d.t.Fatalf("cycle = %+v, want %s with first error %s", s, outcome, first)
	}
	return s
}

func TestCycleDeliversEachRevisionOnce(t *testing.T) {
	d, f := newCycleTest(t)
	f.pageSize = 2
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		f.offer(name, 1, "content of "+name)
	}
	if s := d.wantCycle("complete", "none"); s.pages != 3 || s.entries != 5 || s.saved != 5 || s.receipts != 5 {
		t.Errorf("first cycle = %+v, want 5 files saved from 3 pages", s)
	}
	f.wantReceipts("a r1 saved", "b r1 saved", "c r1 saved", "d r1 saved", "e r1 saved")

	f.fetches = nil
	if s := d.wantCycle("complete", "none"); s.current != 5 || s.saved != 0 {
		t.Errorf("second cycle = %+v, want 5 current files", s)
	}
	f.wantReceipts()
	if len(f.fetches) != 0 {
		t.Errorf("fetched %v again", f.fetches)
	}

	// Y and then X again: B already has X, but the revision is new.
	f.offer("a", 2, "Y")
	d.wantCycle("complete", "none")
	f.offer("a", 3, "content of a")
	d.wantCycle("complete", "none")
	f.wantReceipts("a r2 saved", "a r3 saved")
	if got, err := os.ReadFile(d.path("a")); err != nil || string(got) != "content of a" {
		t.Errorf("a = %q, %v, want the restored content", got, err)
	}
}

func TestDeletedDestinationWaitsForNewRevision(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	d.wantCycle("complete", "none")
	if err := os.Remove(d.path("a")); err != nil {
		t.Fatal(err)
	}
	d.wantCycle("complete", "none")
	d.wantFiles(map[string]string{})
	f.offer("a", 2, "two")
	d.wantCycle("complete", "none")
	d.wantFiles(map[string]string{"a": "two"})
}

func TestCycleContinuesAfterOneFileFails(t *testing.T) {
	for _, tt := range []struct {
		name, first, reason string
		err                 error
	}{
		{"connection", "transfer", "", syscall.ECONNRESET},
		{"refused socket", "transfer", "", &net.OpError{Op: "dial", Err: syscall.EACCES}},
		{"truncated object", "transfer", "", io.ErrUnexpectedEOF},
		{"rejected object", reasonObject, reasonObject, fmt.Errorf("%w: missing", ErrObject)},
		{"full disk", reasonDiskFull, reasonDiskFull, &os.PathError{Op: "write", Err: syscall.ENOSPC}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, f := newCycleTest(t)
			f.offer("a", 1, "one")
			f.offer("b", 1, "two")
			f.fetch = func(e Entry) error {
				if e.Path == "a" {
					return tt.err
				}
				return nil
			}
			d.wantCycle("partial", tt.first)
			d.wantFiles(map[string]string{"b": "two"})
			if tt.reason == "" {
				f.wantReceipts("b r1 saved")
			} else {
				f.wantReceipts("a r1 blocked "+tt.reason, "b r1 saved")
			}
			// The same reason is not reported twice.
			d.wantCycle("partial", tt.first)
			f.wantReceipts()

			f.fetch = nil
			d.wantCycle("complete", "none")
			f.wantReceipts("a r1 saved")
		})
	}
}

func TestCycleRestartsAtFirstPage(t *testing.T) {
	d, f := newCycleTest(t)
	f.pageSize = 1
	f.offer("a", 1, "one")
	f.offer("b", 1, "two")
	f.list = func(call int) error {
		if call == 2 {
			return syscall.ECONNRESET
		}
		return nil
	}
	d.wantCycle("failed", "network")
	d.wantFiles(map[string]string{"a": "one"})
	d.wantCycle("complete", "none")
	if want := []string{"", "a", "", "a"}; !slices.Equal(f.lists, want) {
		t.Errorf("cursors = %q, want %q", f.lists, want)
	}
}

func TestLostReceiptIsSentAgainAfterRestart(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	f.offer("b", 1, "two")
	f.confirm = func(r Receipt) error {
		if r.Path == "a" {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	d.wantCycle("partial", "receipt")
	f.wantReceipts("b r1 saved")
	d.reopen()
	f.confirm = nil
	d.wantCycle("complete", "none")
	f.wantReceipts("a r1 saved")
	d.wantCycle("complete", "none")
	f.wantReceipts()
}

func TestResendStopsWhenSourceIsAway(t *testing.T) {
	d, f := newCycleTest(t)
	for _, name := range []string{"a", "b", "c"} {
		f.offer(name, 1, name)
	}
	calls := 0
	away := false
	f.confirm = func(Receipt) error { calls++; return syscall.ECONNREFUSED }
	f.list = func(int) error {
		if away {
			return syscall.ECONNREFUSED
		}
		return nil
	}
	d.wantCycle("partial", "receipt")
	calls, away = 0, true
	d.wantCycle("unavailable", "network")
	if calls != 1 {
		t.Errorf("tried %d receipts against a source that is away, want 1", calls)
	}
}

func TestUnknownReceiptDoesNotHoldBackOthers(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	f.offer("b", 1, "two")
	f.confirm = func(Receipt) error { return ErrUnknownRevision }
	d.wantCycle("partial", "receipt")
	f.confirm = func(r Receipt) error {
		if r.Path == "a" {
			return ErrUnknownRevision
		}
		return nil
	}
	d.wantCycle("partial", "receipt")
	f.wantReceipts("b r1 saved")
}

func TestCycleRepeatsReceiptsThatTheSourceLost(t *testing.T) {
	d, f := newCycleTest(t)
	f.pageSize = 2
	for _, name := range []string{"a", "b", "c", "d"} {
		f.offer(name, 1, "content of "+name)
	}
	d.wantCycle("complete", "none")
	f.receipts = nil

	f.unconfirmed = []string{"a", "c", "d"}
	d.wantCycle("complete", "none")
	f.wantReceipts("a r1 saved", "c r1 saved", "d r1 saved")

	// A receipt that fails now does not make the file pending again on B, but
	// the source keeps asking for it.
	f.confirm = func(Receipt) error { return errors.New("lost") }
	d.wantCycle("partial", "receipt")
	f.confirm, f.unconfirmed = nil, []string{"a"}
	d.wantCycle("complete", "none")
	f.wantReceipts("a r1 saved")

	// B confirms only what it handled itself.
	f.offer("a", 2, "missing")
	f.fetch = func(Entry) error { return syscall.ECONNRESET }
	d.wantCycle("partial", "transfer")
	f.wantReceipts()
}

func TestCycleNeverGoesBackwards(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 3, "three")
	f.offer("b", 1, "b")
	d.wantCycle("complete", "none")
	f.receipts = nil
	for _, tt := range []struct {
		revision int64
		content  string
	}{{2, "two"}, {3, "other"}} {
		f.offer("a", tt.revision, tt.content)
		f.offer("b", tt.revision, tt.content)
		if s := d.wantCycle("partial", "revision"); s.regressions != 1 {
			t.Errorf("cycle = %+v, want one regression", s)
		}
		if got, err := os.ReadFile(d.path("a")); err != nil || string(got) != "three" {
			t.Errorf("a = %q, %v, want revision 3", got, err)
		}
	}
	f.wantReceipts("b r2 saved", "b r3 saved")
}

func TestCycleStopsForAnotherSource(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	d.wantCycle("complete", "none")
	f.offer("a", 2, "two")
	known := f.folderID

	f.list = func(int) error { return ErrIdentity }
	d.wantCycle("unavailable", "identity")
	f.list = func(int) error { return ErrNotPaired }
	d.wantCycle("unavailable", "not_paired")
	f.list = func(int) error { return ErrProtocol }
	d.wantCycle("unavailable", "protocol")
	f.list = func(int) error { return ErrUnavailable }
	d.wantCycle("unavailable", "unavailable")
	f.list = nil

	f.folderID = newID()
	d.wantCycle("failed", "folder_id")
	b, err := d.state.queries.GetBinding(t.Context())
	if err != nil || b.FolderID != known || b.SeenFolderID != f.folderID {
		t.Errorf("binding = %+v, %v, want %s bound and %s seen", b, err, known, f.folderID)
	}
	d.wantFiles(map[string]string{"a": "one"})

	f.folderID = known
	d.wantCycle("complete", "none")
	if b, err = d.state.queries.GetBinding(t.Context()); err != nil || b.SeenFolderID != "" {
		t.Errorf("binding = %+v, %v, want no seen folder ID", b, err)
	}
}

func TestFileChangedAfterListWaitsForNextCycle(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "old")
	f.offer("b", 1, "other")
	f.fetch = func(e Entry) error {
		if e.Path != "a" || e.Revision != 1 {
			return nil
		}
		f.offer("a", 2, "new")
		return ErrChanged
	}
	d.wantCycle("partial", "changed")
	d.wantFiles(map[string]string{"b": "other"})
	if row, err := d.state.queries.GetDestFile(t.Context(), "a"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("row = %+v, %v, want none", row, err)
	}
	d.wantCycle("complete", "none")
	d.wantFiles(map[string]string{"a": "new", "b": "other"})
	f.wantReceipts("b r1 saved", "a r2 saved")
}

func TestRevocationEndsCycle(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	f.offer("b", 1, "two")
	f.fetch = func(Entry) error { return ErrNotPaired }
	d.wantCycle("failed", "not_paired")
	if len(f.fetches) != 1 {
		t.Errorf("fetched %d objects after losing access, want 1", len(f.fetches))
	}
	f.fetch = nil
	f.confirm = func(Receipt) error { return ErrNotPaired }
	d.wantCycle("failed", "not_paired")
	f.confirm = nil
	d.wantCycle("complete", "none")
	d.wantFiles(map[string]string{"a": "one", "b": "two"})
}

func TestCycleStopsWithoutItsFolder(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	if err := os.Remove(d.path(".storgo/id")); err != nil {
		t.Fatal(err)
	}
	d.wantCycle("failed", "folder")
	d.wantFiles(map[string]string{})
	if len(f.lists) != 0 {
		t.Error("asked the source although the folder is not the bound one")
	}
}

func TestCancellationInterruptsCycle(t *testing.T) {
	for _, during := range []string{"page", "binding", "download", "save", "receipt"} {
		t.Run(during, func(t *testing.T) {
			d, f := newCycleTest(t)
			f.offer("a", 1, "one")
			f.offer("b", 1, "two")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stop := func() error { cancel(); return ctx.Err() }
			switch during {
			case "page":
				f.list = func(int) error { return stop() }
			case "binding":
				// Return a valid page just as the destination shuts down.
				f.list = func(int) error { cancel(); return nil }
			case "download":
				f.fetch = func(Entry) error { return stop() }
			case "save":
				d.at("pending", func() { cancel() })
			case "receipt":
				f.confirm = func(Receipt) error { return stop() }
			}
			if s := d.cycle(ctx); s.outcome != "interrupted" || s.first != "canceled" {
				t.Errorf("cycle = %+v, want interrupted", s)
			}
			if during == "binding" {
				d.reopen()
				b, err := d.state.queries.GetBinding(t.Context())
				if err != nil || b.FolderID != "" || b.SeenFolderID != "" {
					t.Fatalf("binding after restart = %+v, %v, want no folder ID", b, err)
				}
			}
			// What was already being saved ends with its outcome recorded.
			if row := d.row("a"); (during == "save" || during == "receipt") && (row.Outcome != OutcomeSaved || !row.ReceiptPending) {
				t.Errorf("row = %+v, want a saved file with a pending receipt", row)
			}
			f.list, f.fetch, f.confirm = nil, nil, nil
			d.wantCycle("complete", "none")
			d.wantFiles(map[string]string{"a": "one", "b": "two"})
		})
	}
}

func TestRunWaitsBetweenCyclesAndStopsOnStagedEdit(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var waits []time.Duration
	d.wait = func(_ context.Context, delay time.Duration) {
		if waits = append(waits, delay); len(waits) == 2 {
			cancel()
		}
	}
	d.Run(ctx)
	if want := []time.Duration{30 * time.Second, 30 * time.Second}; !slices.Equal(waits, want) {
		t.Errorf("waits = %v, want %v", waits, want)
	}

	// An interrupted swap left an edit that has no free name.
	if err := os.WriteFile(d.path(stagingDir+"/edit"), []byte("edit"), 0600); err != nil {
		t.Fatal(err)
	}
	d.write("a.storgo-local-r2-"+idOf("edit")[:8], "occupied")
	if err := d.state.queries.SetPending(t.Context(), folderdb.SetPendingParams{
		Path: "a", Revision: 2, ObjectID: idOf("two"), PreviousID: idOf("one"), StagedName: "edit",
	}); err != nil {
		t.Fatal(err)
	}
	d.wait = func(context.Context, time.Duration) { t.Error("waited for another cycle") }
	d.Run(t.Context())
	if d.last.outcome != "stopped" || d.last.first != "staged_edit" {
		t.Errorf("last cycle = %+v, want stopped", d.last)
	}
	if _, err := os.Stat(d.path(stagingDir + "/edit")); errors.Is(err, os.ErrNotExist) {
		t.Error("the edit is gone")
	}
}
