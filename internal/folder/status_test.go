package folder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

func (s *sourceTest) run() {
	s.t.Helper()
	start := s.now()
	s.finish(start, s.scan(s.t.Context()))
}

func (s *sourceTest) status() Status {
	s.t.Helper()
	st, err := s.Status(s.t.Context(), "")
	if err != nil {
		s.t.Fatal(err)
	}
	return st
}

func (s *sourceTest) confirm(name, outcome, reason string) {
	s.t.Helper()
	if err := s.Confirm(s.t.Context(), s.receipt(name, outcome, reason)); err != nil {
		s.t.Fatal(err)
	}
}

func TestSourceStatusShowsEachState(t *testing.T) {
	s := newSourceTest(t)
	for _, name := range []string{"blocked", "conflict", "saved", "waiting"} {
		s.write(name, name)
	}
	s.write(".DS_Store", "ignored")
	s.write("too-large", "")
	if err := os.Truncate(s.dir+"/too-large", MaxFileSize+1); err != nil {
		t.Fatal(err)
	}
	s.run()
	s.confirm("blocked", OutcomeBlocked, reasonDiskFull)
	s.confirm("conflict", OutcomeConflict, "")
	s.confirm("saved", OutcomeSaved, "")

	st := s.status()
	want := []string{"blocked blocked disk_full 0", "conflict conflict  1", "saved saved  1", "too-large not_synced too_large 0", "waiting waiting  0"}
	var got []string
	for _, f := range st.Files {
		got = append(got, fmt.Sprintf("%s %s %s %d", f.Path, f.State, f.Reason, f.SavedRevision))
		if (f.SavedAt != nil) != (f.SavedRevision > 0) {
			t.Errorf("%s: saved revision %d at %v", f.Path, f.SavedRevision, f.SavedAt)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("files = %q, want %q", got, want)
	}
	for _, name := range []string{"blocked", "conflict", "saved", "waiting", "not_synced", "ignored"} {
		if st.Counts[name] != 1 {
			t.Errorf("count of %s = %d, want 1", name, st.Counts[name])
		}
	}
	if st.AllSaved || st.LastError != problemTooLarge || st.Role != RoleSource {
		t.Errorf("status = %+v, want an incomplete source", st)
	}

	// A new edit keeps the time of the older receipt but is not saved.
	s.write("saved", "edited")
	s.run()
	for _, f := range s.status().Files {
		if f.Path == "saved" && (f.State != stateWaiting || f.Revision != 2 || f.SavedRevision != 1 || f.SavedAt == nil) {
			t.Errorf("edited file = %+v, want revision 2 waiting after revision 1", f)
		}
	}
}

func TestAllSavedNeedsReceiptsAndGoodScan(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	want := func(what string, all bool) {
		t.Helper()
		if st := s.status(); st.AllSaved != all {
			t.Errorf("%s: all_saved = %v, want %v (%+v)", what, st.AllSaved, all, st)
		}
	}
	want("before the first scan", false)
	if st := s.status(); st.ScannedAt != nil {
		t.Errorf("scanned_at before the first scan = %v, want null", st.ScannedAt)
	}
	clock := time.Unix(100, 0)
	s.now = func() time.Time { return clock }
	s.run()
	want("without a receipt", false)
	s.confirm("a", OutcomeBlocked, reasonIO)
	want("blocked", false)
	s.confirm("a", OutcomeSaved, "")
	want("saved", true)
	s.confirm("a", OutcomeConflict, "")
	want("both versions kept", true)
	if st := s.status(); st.ScannedAt == nil || !st.ScannedAt.Equal(clock) {
		t.Errorf("scanned_at = %v, want the start of the scan", st.ScannedAt)
	}

	s.reopen()
	want("after a restart, before a scan", false)
	s.run()
	want("after the startup scan", true)

	s.write("bad\nname", "x")
	s.run()
	want("with an unsupported name", false)
	if err := os.Remove(s.dir + "/bad\nname"); err != nil {
		t.Fatal(err)
	}
	s.write("._a", "ignored")
	if err := os.Symlink("a", s.dir+"/link"); err != nil {
		t.Fatal(err)
	}
	s.run()
	want("with ignored files and links", true)

	if err := os.Rename(s.dir, s.dir+"-away"); err != nil {
		t.Fatal(err)
	}
	before := s.status().ScannedAt
	clock = clock.Add(time.Minute)
	s.run()
	want("after a failed scan", false)
	if st := s.status(); st.LastError != "folder" || !st.ScannedAt.Equal(*before) {
		t.Errorf("status = %+v, want the folder error and the previous scan time", st)
	}
}

func TestStatusPages(t *testing.T) {
	s, d := newSourceTest(t), newDestTest(t)
	for i := range PageSize + 1 {
		name := fmt.Sprintf("f%03d", i)
		if err := s.state.queries.SaveSourceFile(t.Context(), folderdb.SaveSourceFileParams{Path: name, Revision: 1, ObjectID: idOf(name)}); err != nil {
			t.Fatal(err)
		}
		if err := s.state.queries.AddSourceRevision(t.Context(), folderdb.AddSourceRevisionParams{Path: name, Revision: 1, ObjectID: idOf(name)}); err != nil {
			t.Fatal(err)
		}
		if err := d.commit(t.Context(), Entry{Path: name, Revision: 1, ObjectID: idOf(name)}, result{OutcomeSaved, ""}); err != nil {
			t.Fatal(err)
		}
	}
	for role, status := range map[string]func(string) (Status, error){
		RoleSource: func(after string) (Status, error) { return s.Status(t.Context(), after) },
		RoleDest:   func(after string) (Status, error) { return d.Status(t.Context(), after) },
	} {
		first, err := status("")
		if err != nil || len(first.Files) != PageSize || first.Next == nil || *first.Next != "f255" {
			t.Fatalf("%s: first page has %d files, next %v, %v", role, len(first.Files), first.Next, err)
		}
		last, err := status(*first.Next)
		if err != nil || len(last.Files) != 1 || last.Files[0].Path != "f256" || last.Next != nil {
			t.Errorf("%s: last page = %+v, %v, want f256 only", role, last.Files, err)
		}
		if _, err := status("../x"); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s: invalid cursor error = %v, want %v", role, err, ErrInvalidCursor)
		}
	}
}

func TestAcceptNewFolderIDKeepsLocalEdits(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("edited", 5, "one")
	f.offer("same", 5, "same")
	d.wantCycle("complete", "none")
	d.finish(d.now(), d.cycle(t.Context()))
	if st, err := d.Status(t.Context(), ""); err != nil || !st.AllSaved || st.FolderID != f.folderID {
		t.Errorf("status = %+v, %v, want everything saved", st, err)
	}
	d.write("edited", "local")
	old := f.folderID
	if err := d.Accept(t.Context(), old); err != nil {
		t.Errorf("accepting the bound ID = %v, want nil", err)
	}

	// The source lost its index, so revisions restart under a new ID.
	f.folderID = newID()
	f.offer("edited", 1, "two")
	f.offer("same", 1, "same")
	if err := d.Accept(t.Context(), f.folderID); !errors.Is(err, ErrFolderNotSeen) {
		t.Errorf("accepting an ID that B has not seen = %v, want %v", err, ErrFolderNotSeen)
	}
	d.finish(d.now(), d.wantCycle("failed", "folder_id"))
	st, err := d.Status(t.Context(), "")
	if err != nil || st.AllSaved || st.FolderID != old || st.SeenFolderID != f.folderID || st.LastError != "folder_id" {
		t.Errorf("status = %+v, %v, want the new ID waiting", st, err)
	}
	for _, id := range []string{"", newID(), old} {
		if err := d.Accept(t.Context(), id); !errors.Is(err, ErrFolderNotSeen) {
			t.Errorf("Accept(%q) = %v, want %v", id, err, ErrFolderNotSeen)
		}
	}
	f.receipts = nil
	if err := d.Accept(t.Context(), f.folderID); err != nil {
		t.Fatal(err)
	}
	if st, err := d.Status(t.Context(), ""); err != nil || st.AllSaved || st.Counts[stateWaiting] != 2 {
		t.Errorf("status = %+v, %v, want 2 files waiting", st, err)
	}
	d.wantCycle("complete", "none")
	f.wantReceipts("edited r1 conflict", "same r1 saved")
	d.wantFiles(map[string]string{"edited": "local", "edited.storgo-conflict-r1": "two", "same": "same"})
}

func TestDestStatusIsNotSavedWithPendingReceipt(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	f.confirm = func(Receipt) error { return errors.New("lost") }
	d.finish(d.now(), d.cycle(t.Context()))
	st, err := d.Status(t.Context(), "")
	if err != nil || st.AllSaved || st.Counts["pending_receipts"] != 1 || !st.Files[0].ReceiptPending || st.Files[0].State != OutcomeSaved {
		t.Errorf("status = %+v, %v, want a saved file with a pending receipt", st, err)
	}
}

func TestSourceStatusReadsOneMoment(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.run()
	receipts := []Receipt{s.receipt("a", OutcomeSaved, ""), s.receipt("a", OutcomeConflict, "")}
	wantStableStatus(t, s.Status, func(i int) error { return s.Confirm(t.Context(), receipts[i%2]) })
}

// wantStableStatus changes the only file of a role while it reads the status.
// The counts and the file must always agree.
func wantStableStatus(t *testing.T, status func(context.Context, string) (Status, error), change func(i int) error) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		var err error
		for i := 0; i < 40 && err == nil; i++ {
			err = change(i)
		}
		done <- err
	}()
	for {
		st, err := status(t.Context(), "")
		if err != nil {
			t.Error(err)
		} else if f := st.Files[0]; st.Counts[f.State] != 1 {
			t.Errorf("counts = %v, want 1 file as %s", st.Counts, f.State)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
			return
		default:
			if t.Failed() {
				<-done
				return
			}
		}
	}
}

func TestDestStatusReadsOneMoment(t *testing.T) {
	d, f := newCycleTest(t)
	f.offer("a", 1, "one")
	d.wantCycle("complete", "none")
	e := Entry{Path: "a", Revision: 1, ObjectID: idOf("one"), Size: 3}
	results := []result{{OutcomeSaved, ""}, {OutcomeConflict, ""}}
	wantStableStatus(t, d.Status, func(i int) error { return d.commit(t.Context(), e, results[i%2]) })
}
