package folder

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// resetOffline does to a stopped node what a new identity needs.
func resetOffline(t *testing.T, data, dest string, objects DestObjects) error {
	t.Helper()
	o, err := OpenOffline(t.Context(), data, dest, objects)
	if err != nil {
		return err
	}
	defer o.Close()
	if err := o.Recover(t.Context()); err != nil {
		return err
	}
	return o.Forget(t.Context())
}

func TestOfflineWithoutFolder(t *testing.T) {
	data := t.TempDir()
	if err := resetOffline(t, data, "", nil); err != nil {
		t.Error(err)
	}
	if entries, err := os.ReadDir(data); err != nil || len(entries) != 0 {
		t.Errorf("data directory = %v, %v, want it empty", entries, err)
	}
}

func TestOfflineSourceForgetsReceipts(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	s.confirm("a", OutcomeSaved, "")
	before, _, err := s.Binding(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	for range 2 {
		if err := resetOffline(t, s.data, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if s.Source, err = OpenPairedSource(t.Context(), s.data, s.dir, s.objects, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if id, from, err := s.Binding(t.Context()); err != nil || id != before || from != "" {
		t.Errorf("binding = %q, %q, %v, want folder %q without a sender", id, from, err, before)
	}
	if st, err := s.Status(t.Context(), ""); err != nil || st.Counts[stateWaiting] != 1 || st.AllSaved {
		t.Errorf("status = %+v, %v, want one waiting file", st, err)
	}
}

func TestPairedSourceKeepsReceiptsOnRestart(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	s.confirm("a", OutcomeSaved, "")
	s.Close()
	var err error
	if s.Source, err = OpenPairedSource(t.Context(), s.data, s.dir, s.objects, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if _, from, err := s.Binding(t.Context()); err != nil || from != s.dest {
		t.Errorf("sender = %q, %v, want %q", from, err, s.dest)
	}
	if st, err := s.Status(t.Context(), ""); err != nil || st.Counts[OutcomeSaved] != 1 {
		t.Errorf("status = %+v, %v, want one saved file", st, err)
	}
}

func TestOfflineDestKeepsLocalEdits(t *testing.T) {
	d := newDestTest(t)
	same, edited := d.entry("same", 1, "one"), d.entry("edited", 1, "two")
	d.want(same, OutcomeSaved, "")
	d.want(edited, OutcomeSaved, "")
	d.write("edited", "local")
	before, err := os.Stat(filepath.Join(d.dir, "same"))
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if err := resetOffline(t, d.data, d.dir, d.objects); err != nil {
		t.Fatal(err)
	}
	d.reopen()
	if row := d.row("same"); row.Outcome != "" || row.ReceiptPending || row.DeliveredID != same.ObjectID {
		t.Errorf("row = %+v, want no outcome and the delivered object", row)
	}
	d.want(same, OutcomeSaved, "")
	d.want(edited, OutcomeConflict, "")
	if after, err := os.Stat(filepath.Join(d.dir, "same")); err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the unchanged file was written again: %v", err)
	}
	d.wantFiles(map[string]string{"same": "one", "edited": "local", "edited.storgo-conflict-r1": "two"})
}

func TestOfflineDestFinishesInterruptedWrite(t *testing.T) {
	local := "docs/a.storgo-local-r2-" + idOf("late edit")[:8] + ".txt"
	check := func(point, edit string, want map[string]string) {
		t.Run(point+"/"+edit, func(t *testing.T) {
			d := newDestTest(t)
			d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
			d.crash(point, edit)
			d.Close()
			if err := resetOffline(t, d.data, d.dir, d.objects); err != nil {
				t.Fatal(err)
			}
			d.reopen()
			if row := d.row("docs/a.txt"); row.Outcome != "" || row.ReceiptPending || row.Revision != 0 {
				t.Errorf("row = %+v, want no outcome from before the reset", row)
			}
			d.want(d.entry("docs/a.txt", 2, "two"), OutcomeSaved, "")
			d.wantFiles(want)
		})
	}
	for _, point := range savePoints {
		check(point, "", map[string]string{"docs/a.txt": "two"})
	}
	for _, point := range []string{"changed", "committed", "removed"} {
		check(point, "late edit", map[string]string{"docs/a.txt": "two", local: "late edit"})
	}
}

func TestOfflineDestStopsBeforeLosingAnything(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("a", 1, "one"), OutcomeSaved, "")
	d.write(stagingDir+"/unknown", "only copy")
	want := d.row("a")
	d.Close()
	check := func(name, dir string, wantErr error) {
		t.Helper()
		if err := resetOffline(t, d.data, dir, d.objects); err == nil || wantErr != nil && !errors.Is(err, wantErr) {
			t.Errorf("%s: %v, want %v", name, err, wantErr)
		}
		d.reopen()
		if got := d.row("a"); got != want {
			t.Errorf("%s: row = %+v, want %+v", name, got, want)
		}
		d.Close()
	}
	check("unknown staged file", d.dir, errStagedEdit)
	check("folder not mounted", t.TempDir(), errBinding)
	check("folder missing", filepath.Join(t.TempDir(), "none"), errFolder)
	check("folder not named", "", nil)
	if b, err := os.ReadFile(filepath.Join(d.dir, stagingDir, "unknown")); err != nil || string(b) != "only copy" {
		t.Errorf("staged file = %q, %v, want it untouched", b, err)
	}
}
