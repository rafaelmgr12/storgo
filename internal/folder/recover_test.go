package folder

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/store"
)

var savePoints = []string{"staged", "pending", "changed", "committed", "removed"}

// TestCrashHelper runs in a child process and kills itself at one point.
func TestCrashHelper(t *testing.T) {
	point := os.Getenv("STORGO_CRASH_POINT")
	if point == "" {
		t.Skip("runs only as a child process")
	}
	d := &destTest{t: t, data: os.Getenv("STORGO_CRASH_DATA"), dir: os.Getenv("STORGO_CRASH_DIR")}
	d.objects = store.NewObjectStore(filepath.Join(d.data, "storage"))
	d.reopen()
	edit := os.Getenv("STORGO_CRASH_EDIT")
	d.step = func(p string) {
		if p == "compared" && edit != "" {
			d.write("docs/a.txt", edit)
		}
		if p == point {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
	d.deliver(d.entry("docs/a.txt", 2, "two"))
	t.Fatal("the child survived")
}

func TestSavePointsMatchTheHelper(t *testing.T) {
	d := newDestTest(t)
	var got []string
	d.step = func(p string) { got = append(got, p) }
	d.want(d.entry("a", 1, "one"), OutcomeSaved, "")
	got = slices.DeleteFunc(got, func(p string) bool { return p == "compared" })
	if !slices.Equal(got, savePoints) {
		t.Errorf("points = %v, want %v", got, savePoints)
	}
}

// crash delivers revision 2 of docs/a.txt in a child process that dies at
// point. A nonempty edit is saved between the comparison and the swap.
func (d *destTest) crash(point, edit string) {
	d.t.Helper()
	d.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
	cmd.Env = append(os.Environ(), "STORGO_CRASH_POINT="+point, "STORGO_CRASH_DATA="+d.data,
		"STORGO_CRASH_DIR="+d.dir, "STORGO_CRASH_EDIT="+edit)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		d.t.Fatalf("child = %v, want it killed: %s", err, out)
	}
	d.reopen()
}

func (d *destTest) recoverOnce() error {
	d.t.Helper()
	root, err := d.state.openRoot()
	if err != nil {
		d.t.Fatal(err)
	}
	defer root.Close()
	return d.recover(d.t.Context(), root)
}

func (d *destTest) loseDatabase() {
	d.t.Helper()
	d.Close()
	if err := os.Remove(filepath.Join(d.data, "folder.db")); err != nil {
		d.t.Fatal(err)
	}
	d.reopen()
}

func TestCrashDuringDelivery(t *testing.T) {
	conflict := "docs/a.storgo-conflict-r2.txt"
	for _, tt := range []struct {
		name    string
		prepare func(d *destTest)
		outcome string
		want    map[string]string
	}{
		{"new file", func(*destTest) {}, OutcomeSaved, map[string]string{"docs/a.txt": "two"}},
		{"replacement", func(d *destTest) {
			d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
		}, OutcomeSaved, map[string]string{"docs/a.txt": "two"}},
		{"conflict", func(d *destTest) {
			d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
			d.write("docs/a.txt", "local")
		}, OutcomeConflict, map[string]string{"docs/a.txt": "local", conflict: "two"}},
	} {
		for _, point := range savePoints {
			t.Run(tt.name+"/"+point, func(t *testing.T) {
				d := newDestTest(t)
				tt.prepare(d)
				d.crash(point, "")
				d.want(d.entry("docs/a.txt", 2, "two"), tt.outcome, "")
				d.wantFiles(tt.want)
			})
		}
	}
}

// The source may have moved on by the time that B restarts. A file that B
// itself wrote must not look like a local edit.
func TestCrashAfterReplacementIsNotAConflictWithNextRevision(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
	d.crash("changed", "")
	d.want(d.entry("docs/a.txt", 3, "three"), OutcomeSaved, "")
	d.wantFiles(map[string]string{"docs/a.txt": "three"})
}

func TestCrashAfterSwapKeepsLocalEdit(t *testing.T) {
	local := "docs/a.storgo-local-r2-" + idOf("late edit")[:8] + ".txt"
	want := map[string]string{"docs/a.txt": "two", local: "late edit"}
	for _, point := range []string{"changed", "committed", "removed"} {
		t.Run(point, func(t *testing.T) {
			d := newDestTest(t)
			d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
			d.crash(point, "late edit")
			if err := d.recoverOnce(); err != nil {
				t.Fatal(err)
			}
			d.wantFiles(want)
			if row := d.row("docs/a.txt"); row.Outcome != OutcomeConflict || row.Revision != 2 {
				t.Errorf("row = %+v, want a conflict at revision 2", row)
			}
			d.want(d.entry("docs/a.txt", 3, "three"), OutcomeSaved, "")
		})
	}
}

func TestEditAfterCrashedLinkMakesNoExtraCopy(t *testing.T) {
	d := newDestTest(t)
	d.crash("changed", "")
	d.write("docs/a.txt", "edited after the crash")
	if err := d.recoverOnce(); err != nil {
		t.Fatal(err)
	}
	d.wantFiles(map[string]string{"docs/a.txt": "edited after the crash"})
	if row := d.row("docs/a.txt"); row.Outcome != OutcomeSaved || !row.ReceiptPending {
		t.Errorf("row = %+v, want revision 2 saved with a pending receipt", row)
	}
	// The edit is still protected from the next revision.
	d.want(d.entry("docs/a.txt", 3, "three"), OutcomeConflict, "")
}

func TestRecoveryStopsWhenLocalEditCannotBeSaved(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
	d.crash("changed", "late edit")
	local := "docs/a.storgo-local-r2-" + idOf("late edit")[:8] + ".txt"
	d.write(local, "occupied")
	for range 2 {
		if err := d.recoverOnce(); !errors.Is(err, errStagedEdit) {
			t.Fatalf("recover error = %v, want %v", err, errStagedEdit)
		}
	}
	staged, err := filepath.Glob(d.path(stagingDir + "/*"))
	if err != nil || len(staged) != 1 {
		t.Fatalf("staging holds %v, %v, want the edit", staged, err)
	}
	if got, err := os.ReadFile(staged[0]); err != nil || string(got) != "late edit" {
		t.Errorf("staged file = %q, %v, want the edit", got, err)
	}

	if err := os.Remove(d.path(local)); err != nil {
		t.Fatal(err)
	}
	if err := d.recoverOnce(); err != nil {
		t.Fatal(err)
	}
	d.wantFiles(map[string]string{"docs/a.txt": "two", local: "late edit"})
}

func TestRecoveryReturnsSwappedDirectory(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
	d.crash("pending", "")
	staged, err := filepath.Glob(d.path(stagingDir + "/*"))
	if err != nil || len(staged) != 1 {
		t.Fatalf("staging holds %v, %v, want one file", staged, err)
	}
	// Reproduce a crash right after a swap with a directory.
	name := strings.TrimPrefix(filepath.ToSlash(staged[0]), filepath.ToSlash(d.dir)+"/")
	os.Remove(d.path("docs/a.txt"))
	if err := os.Mkdir(d.path("docs/a.txt"), 0700); err != nil {
		t.Fatal(err)
	}
	d.write("docs/a.txt/inside", "kept")
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := swap(root, name, "docs/a.txt"); err != nil {
		t.Fatal(err)
	}

	d.want(d.entry("docs/a.txt", 2, "two"), OutcomeBlocked, reasonPath)
	d.wantFiles(map[string]string{"docs/a.txt/inside": "kept"})
}

// Without folder.db, nothing says what a staged file is. B must keep it unless
// its bytes exist elsewhere.
func TestLostDatabaseKeepsStagedEdit(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
	d.crash("changed", "late edit")
	d.loseDatabase()

	for range 2 { // A restart must not remove it either.
		if err := d.recoverOnce(); !errors.Is(err, errStagedEdit) {
			t.Fatalf("recover error = %v, want %v", err, errStagedEdit)
		}
	}
	staged, err := filepath.Glob(d.path(stagingDir + "/*"))
	if err != nil || len(staged) != 1 {
		t.Fatalf("staging holds %v, %v, want the edit", staged, err)
	}
	if got, err := os.ReadFile(staged[0]); err != nil || string(got) != "late edit" {
		t.Errorf("staged file = %q, %v, want the edit", got, err)
	}

	// The operator moves the file out of staging, and B continues.
	if err := os.Remove(staged[0]); err != nil {
		t.Fatal(err)
	}
	if err := d.recoverOnce(); err != nil {
		t.Errorf("recover without the staged edit = %v, want nil", err)
	}
}

func TestLostDatabaseRemovesDisposableFiles(t *testing.T) {
	d := newDestTest(t)
	d.want(d.entry("docs/a.txt", 1, "one"), OutcomeSaved, "")
	d.crash("changed", "") // Staging holds revision 1, which is also stored.
	d.write(stagingDir+"/0123456789abcdef"+partSuffix, "tw")
	d.loseDatabase()
	if err := d.recoverOnce(); err != nil {
		t.Fatal(err)
	}
	d.wantFiles(map[string]string{"docs/a.txt": "two"})
}
