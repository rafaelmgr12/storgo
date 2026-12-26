package folder

import (
	"context"
	"errors"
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

	list  func(call int) error
	fetch func(e Entry) error

	lists   []string
	fetches []string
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

func (f *fakeRemote) Fetch(_ context.Context, e Entry) error {
	f.fetches = append(f.fetches, e.Path)
	if f.fetch != nil {
		if err := f.fetch(e); err != nil {
			return err
		}
	}
	return f.d.objects.PutVerified(e.ObjectID, e.Size, strings.NewReader(f.files[e.ObjectID]))
}

func (d *destTest) wantCycle(outcome, first string) cycleSummary {
	d.t.Helper()
	s := d.cycle(d.t.Context())
	if s.outcome != outcome || s.first != first {
		d.t.Fatalf("cycle = %+v, want %s with first error %s", s, outcome, first)
	}
	return s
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
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	f.offer("b", 1, "two")
	f.fetch = func(e Entry) error {
		if e.Path == "a" {
			return syscall.ECONNRESET
		}
		return nil
	}
	d.wantCycle("partial", "transfer")
	d.wantFiles(map[string]string{"b": "two"})
	f.fetch = nil
	d.wantCycle("complete", "none")
	d.wantFiles(map[string]string{"a": "one", "b": "two"})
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

func TestCycleNeverGoesBackwards(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 3, "three")
	f.offer("b", 1, "b")
	d.wantCycle("complete", "none")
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
}

func TestCycleStopsForAnotherSource(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	d.wantCycle("complete", "none")
	f.offer("a", 2, "two")
	known := f.folderID

	f.list = func(int) error { return ErrIdentity }
	d.wantCycle("unavailable", "identity")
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
