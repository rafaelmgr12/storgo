package folder

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
)

func openFolderV1(t *testing.T, data string, b folderdb.GetBindingRow) *sql.DB {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(data, "folder.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	const name = "migrations/0001_folder.sql"
	first, err := migrations.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlitedb.Migrate(t.Context(), db, fstest.MapFS{name: {Data: first}}); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO binding VALUES (1, ?, ?, ?, ?)", b.Role, b.RootID, b.FolderID, b.SeenFolderID)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func wantBindingV2(t *testing.T, db *sql.DB, want folderdb.GetBindingRow) {
	t.Helper()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("folder version = %d, %v, want 2", version, err)
	}
	if got, err := folderdb.New(db).GetBinding(t.Context()); err != nil || got != want {
		t.Fatalf("binding = %+v, %v, want %+v", got, err, want)
	}
}

func TestRestartBetweenMigrationAndReceiptCheck(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s.data = t.TempDir()
	b := folderdb.GetBindingRow{Role: RoleSource, RootID: s.state.rootID, FolderID: newID()}
	db := openFolderV1(t, s.data, b)
	if _, err := db.Exec("INSERT INTO source_files VALUES ('a', 2, ?, 3, 0, 1, '')", idOf("one")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO source_revisions VALUES
		('a', 1, ?, 'blocked', 'disk_full', 100), ('a', 2, ?, 'saved', '', 200)`, idOf("old"), idOf("one")); err != nil {
		t.Fatal(err)
	}

	// Stop after SQL commits, before OpenSource knows who sent the receipts.
	if err := sqlitedb.Migrate(t.Context(), db, migrations); err != nil {
		t.Fatal(err)
	}
	wantBindingV2(t, db, b)
	var count int
	err := db.QueryRow("SELECT count(*) FROM source_revisions WHERE outcome != ''").Scan(&count)
	if err != nil || count != 2 {
		t.Fatalf("receipts after migration = %d, %v, want both", count, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s.reopen()
	b.ReceiptsFrom = s.dest
	wantBindingV2(t, s.state.db, b)
	for i, content := range []string{"old", "one"} {
		want := folderdb.SourceRevision{Path: "a", Revision: int64(i + 1), ObjectID: idOf(content)}
		if got := s.revision("a", want.Revision); got != want {
			t.Errorf("revision = %+v, want %+v", got, want)
		}
	}
	s.run()
	st := s.status()
	if st.AllSaved || st.FolderID != b.FolderID || len(st.Files) != 1 || st.ScannedAt == nil {
		t.Fatalf("status after restarting = %+v, want the same folder awaiting a receipt", st)
	}
	f := st.Files[0]
	if f.Path != "a" || f.State != stateWaiting || f.Revision != 2 || f.SavedRevision != 0 || f.SavedAt != nil {
		t.Errorf("file = %+v, want revision 2 waiting without a confirmation time", f)
	}
}

func TestReceiverChangeRollsBackWithReceipts(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.run()
	s.confirm("a", OutcomeSaved, "")
	saved := s.revision("a", 1)
	b, err := s.state.queries.GetBinding(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// Fail the binding update only once the previous outcome has been cleared.
	_, err = s.state.db.Exec(`CREATE TEMP TRIGGER fail_receiver BEFORE UPDATE OF receipts_from ON binding
		WHEN (SELECT outcome FROM source_revisions WHERE path = 'a' AND revision = 1) = ''
		BEGIN SELECT RAISE(ABORT, 'receiver write failed'); END`)
	if err != nil {
		t.Fatal(err)
	}
	s.dest = newID()
	err = s.state.acceptReceiptsFrom(t.Context(), s.dest)
	if err == nil || !strings.Contains(err.Error(), "receiver write failed") {
		t.Fatalf("changing receiver = %v, want the injected failure", err)
	}
	wantBindingV2(t, s.state.db, b)
	if got := s.revision("a", 1); got != saved {
		t.Fatalf("receipt after rollback = %+v, want %+v", got, saved)
	}

	s.reopen()
	b.ReceiptsFrom = s.dest
	wantBindingV2(t, s.state.db, b)
	s.run()
	if st := s.status(); st.AllSaved || st.Counts[stateWaiting] != 1 {
		t.Fatalf("status on retry = %+v, want a new receipt", st)
	}
	s.confirm("a", OutcomeSaved, "")
	fresh := s.revision("a", 1)
	s.reopen()
	s.run()
	if got := s.revision("a", 1); got != fresh || fresh.ConfirmedAt == 0 || !s.status().AllSaved {
		t.Errorf("receipt on restart = %+v, want the new confirmation %+v", got, fresh)
	}
}

func TestUpgradeKeepsPendingWorkUntilRecovery(t *testing.T) {
	d, f := newCycleTest(t)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d.data = t.TempDir()
	b := folderdb.GetBindingRow{Role: RoleDest, RootID: d.state.rootID, FolderID: f.folderID}
	db := openFolderV1(t, d.data, b)
	a := d.entry("a", 1, "one")
	old := d.entry("b.txt", 1, "old")
	next := d.entry("b.txt", 2, "two")
	if _, err := db.Exec(`INSERT INTO dest_files VALUES
		('a', 1, ?1, ?1, 'saved', '', 1), ('b.txt', 1, ?2, ?2, 'saved', '', 0)`, a.ObjectID, old.ObjectID); err != nil {
		t.Fatal(err)
	}
	pending := folderdb.GetPendingRow{
		Path: next.Path, Revision: 2, ObjectID: next.ObjectID,
		PreviousID: old.ObjectID, StagedName: "0123456789abcdef",
	}
	_, err := db.Exec("INSERT INTO dest_pending VALUES (1, 'b.txt', 2, ?, ?, ?)", next.ObjectID, old.ObjectID, pending.StagedName)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// A crash just after the swap left the only copy of an edit in staging.
	if err := os.MkdirAll(d.path(stagingDir), 0700); err != nil {
		t.Fatal(err)
	}
	staged := stagingDir + "/" + pending.StagedName
	d.write("a", "one")
	d.write("b.txt", "two")
	d.write(staged, "local edit")
	d.reopen()
	wantBindingV2(t, d.state.db, b)
	d.wantFiles(map[string]string{"a": "one", "b.txt": "two", staged: "local edit"})
	if got, err := d.state.queries.GetPending(t.Context()); err != nil || got != pending {
		t.Fatalf("pending = %+v, %v, want %+v", got, err, pending)
	}
	if got := d.row("a"); !got.ReceiptPending || got.DeliveredID != a.ObjectID || got.Outcome != OutcomeSaved {
		t.Fatalf("pending receipt = %+v, want a saved", got)
	}
	if got := d.row("b.txt"); got.DeliveredID != old.ObjectID || got.Revision != 1 {
		t.Fatalf("previous delivery = %+v, want revision 1", got)
	}

	f.offer("a", 1, "one")
	f.offer("b.txt", 2, "two")
	d.wantCycle("complete", "none")
	f.wantReceipts("a r1 saved", "b.txt r2 conflict")
	local := "b.storgo-local-r2-" + idOf("local edit")[:8] + ".txt"
	want := map[string]string{"a": "one", "b.txt": "two", local: "local edit"}
	d.wantFiles(want)
	d.reopen()
	d.wantCycle("complete", "none")
	f.wantReceipts()
	d.wantFiles(want)
	if _, err := d.state.queries.GetPending(t.Context()); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("pending delivery after recovery: %v, want no row", err)
	}
	got := d.row("b.txt")
	if got.ReceiptPending || got.DeliveredID != next.ObjectID || got.Outcome != OutcomeConflict || len(f.fetches) != 0 {
		t.Errorf("recovered delivery = %+v, fetches = %v, want a confirmed conflict without fetching", got, f.fetches)
	}
}
