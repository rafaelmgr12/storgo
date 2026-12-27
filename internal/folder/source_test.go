package folder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
)

func TestPageCoversEveryListedEntryOnce(t *testing.T) {
	for _, n := range []int{0, 1, 255, 256, 257, 513} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s := newSourceTest(t)
			tx, err := s.state.db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			q := s.state.queries.WithTx(tx)
			var want []string
			for i := range n {
				p := fmt.Sprintf("dir%d/file-%d", i%7, i)
				want = append(want, p)
				if err := q.SaveSourceFile(t.Context(), folderdb.SaveSourceFileParams{Path: p, Revision: 1, ObjectID: idOf(p)}); err != nil {
					t.Fatal(err)
				}
			}
			// Neither a file without a revision nor a deleted one is an entry.
			if err := q.SetSourceProblem(t.Context(), folderdb.SetSourceProblemParams{Path: "big", Problem: problemTooLarge}); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(`INSERT INTO source_files VALUES ('gone', 1, ?, 0, 0, 0, '')`, idOf("gone")); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			slices.Sort(want)

			var got []string
			after, pages := "", 0
			for {
				p, err := s.Page(t.Context(), after)
				if err != nil {
					t.Fatal(err)
				}
				pages++
				for _, e := range p.Entries {
					got = append(got, e.Path)
				}
				if after = p.Next; after == "" {
					break
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("paged %d entries, want %d in byte order", len(got), len(want))
			}
			if wantPages := max(1, (n+PageSize-1)/PageSize); pages != wantPages {
				t.Errorf("pages = %d, want %d", pages, wantPages)
			}
		})
	}
}

func TestUnconfirmedListsFilesWithoutFinalOutcome(t *testing.T) {
	s := newSourceTest(t)
	for _, name := range []string{"blocked", "conflict", "edited", "gone", "saved", "waiting"} {
		s.write(name, name)
	}
	s.scanOnce("complete")
	for name, outcome := range map[string]string{"blocked": OutcomeBlocked, "conflict": OutcomeConflict, "edited": OutcomeSaved, "saved": OutcomeSaved} {
		reason := ""
		if outcome == OutcomeBlocked {
			reason = reasonIO
		}
		if err := s.Confirm(t.Context(), s.receipt(name, outcome, reason)); err != nil {
			t.Fatal(err)
		}
	}
	s.write("edited", "second version")
	if err := os.Remove(filepath.Join(s.dir, "gone")); err != nil {
		t.Fatal(err)
	}
	s.scanOnce("complete")

	list := func(after string) (got []string) {
		p, err := s.Unconfirmed(t.Context(), after)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range p.Entries {
			got = append(got, fmt.Sprintf("%s r%d", e.Path, e.Revision))
		}
		return got
	}
	if got, want := list(""), []string{"blocked r1", "edited r2", "waiting r1"}; !slices.Equal(got, want) {
		t.Errorf("unconfirmed = %q, want %q", got, want)
	}
	if got, want := list("blocked"), []string{"edited r2", "waiting r1"}; !slices.Equal(got, want) {
		t.Errorf("unconfirmed after blocked = %q, want %q", got, want)
	}
}

func TestConfirmRejectsReceiptForUnknownRevision(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	valid := s.receipt("a", OutcomeSaved, "")
	for name, change := range map[string]func(*Receipt){
		"folder":           func(r *Receipt) { r.FolderID = newID() },
		"path":             func(r *Receipt) { r.Path = "b" },
		"hostile path":     func(r *Receipt) { r.Path = "../a" },
		"revision":         func(r *Receipt) { r.Revision++ },
		"object":           func(r *Receipt) { r.ObjectID = idOf("other") },
		"outcome":          func(r *Receipt) { r.Outcome = "done" },
		"free-form reason": func(r *Receipt) { r.Outcome, r.Reason = OutcomeBlocked, "<script>" },
		"saved reason":     func(r *Receipt) { r.Reason = reasonIO },
	} {
		t.Run(name, func(t *testing.T) {
			r := valid
			change(&r)
			if err := s.Confirm(t.Context(), r); !errors.Is(err, ErrUnknownRevision) {
				t.Errorf("Confirm(%+v) = %v, want %v", r, err, ErrUnknownRevision)
			}
		})
	}
	if got := s.revision("a", 1); got.Outcome != "" {
		t.Errorf("outcome after rejected receipts = %q, want none", got.Outcome)
	}
}

func (s *sourceTest) receipt(name, outcome, reason string) Receipt {
	s.t.Helper()
	p, err := s.Page(s.t.Context(), "")
	if err != nil {
		s.t.Fatal(err)
	}
	row := s.row(name)
	return Receipt{FolderID: p.FolderID, Path: name, Revision: row.Revision, ObjectID: row.ObjectID, Outcome: outcome, Reason: reason}
}

func (s *sourceTest) revision(name string, n int64) folderdb.SourceRevision {
	s.t.Helper()
	row, err := s.state.queries.GetSourceRevision(s.t.Context(), folderdb.GetSourceRevisionParams{Path: name, Revision: n})
	if err != nil {
		s.t.Fatal(err)
	}
	return row
}

func TestNewDestinationStartsWithoutReceipts(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.run()
	s.write("a", "two")
	s.run()
	s.confirm("a", OutcomeSaved, "")
	s.reopen()
	s.run()
	if st := s.status(); !st.AllSaved {
		t.Fatalf("status with the same destination = %+v, want everything saved", st)
	}

	s.dest = newID()
	s.reopen()
	s.run()
	st := s.status()
	if f := st.Files[0]; st.AllSaved || f.State != stateWaiting || f.Revision != 2 || f.SavedRevision != 0 || f.SavedAt != nil {
		t.Errorf("status with a new destination = %+v, want revision 2 waiting", st)
	}
	// An old outcome would also have hidden that the new destination is blocked.
	s.confirm("a", OutcomeBlocked, reasonDiskFull)
	if f := s.status().Files[0]; f.State != OutcomeBlocked {
		t.Errorf("file = %+v, want it blocked", f)
	}
}

// Version 1 did not record who sent a receipt, so none can be trusted.
func TestUpgradeForgetsReceiptsOfUnknownNode(t *testing.T) {
	s := newSourceTest(t)
	s.Close()
	path := filepath.Join(s.data, "folder.db")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := migrations.ReadFile("migrations/0001_folder.sql")
	if err != nil {
		t.Fatal(err)
	}
	folderID, id := newID(), idOf("one")
	if _, err := db.Exec(string(first) + "PRAGMA user_version = 1;"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO binding VALUES (1, 'source', ?, ?, '')`, s.state.rootID, folderID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO source_files VALUES ('a', 3, ?, 3, 0, 1, '')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO source_revisions VALUES ('a', 3, ?, 'saved', '', 100)`, id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s.reopen()
	st := s.status()
	if len(st.Files) != 1 || st.FolderID != folderID || st.Files[0].Revision != 3 || st.Files[0].State != stateWaiting {
		t.Errorf("status after the upgrade = %+v, want the same folder with revision 3 waiting", st)
	}
}

func TestConfirmKeepsFinalOutcome(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	clock := time.Unix(100, 0)
	s.now = func() time.Time { clock = clock.Add(time.Second); return clock }

	steps := []struct {
		outcome, reason         string
		wantOutcome, wantReason string
		wantTime                int64
	}{
		{OutcomeBlocked, reasonDiskFull, OutcomeBlocked, reasonDiskFull, 101},
		{OutcomeBlocked, reasonDiskFull, OutcomeBlocked, reasonDiskFull, 101},
		{OutcomeBlocked, reasonPermission, OutcomeBlocked, reasonPermission, 102},
		{OutcomeSaved, "", OutcomeSaved, "", 103},
		{OutcomeSaved, "", OutcomeSaved, "", 103},
		{OutcomeBlocked, reasonIO, OutcomeSaved, "", 103},
		{OutcomeConflict, "", OutcomeConflict, "", 104},
	}
	for i, step := range steps {
		if err := s.Confirm(t.Context(), s.receipt("a", step.outcome, step.reason)); err != nil {
			t.Fatal(err)
		}
		got := s.revision("a", 1)
		if got.Outcome != step.wantOutcome || got.Reason != step.wantReason || got.ConfirmedAt != step.wantTime*1e9 {
			t.Errorf("step %d: %+v, want %+v", i, got, step)
		}
	}

	s.write("a", "two")
	s.scanOnce("complete")
	if got := s.revision("a", 2); got.Outcome != "" {
		t.Errorf("a receipt for revision 1 marked revision 2 as %q", got.Outcome)
	}
}
