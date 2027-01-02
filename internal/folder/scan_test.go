package folder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// hookedObjects runs afterPut once the bytes of a file are stored.
type hookedObjects struct {
	*store.ObjectStore
	afterPut func()
}

func (o *hookedObjects) Put(r io.Reader) (string, error) {
	id, err := o.ObjectStore.Put(r)
	if o.afterPut != nil {
		o.afterPut()
	}
	return id, err
}

type sourceTest struct {
	*Source
	t       *testing.T
	data    string
	dir     string
	dest    string
	objects *hookedObjects
}

func newSourceTest(t *testing.T) *sourceTest {
	t.Helper()
	data := t.TempDir()
	s := &sourceTest{t: t, data: data, dir: t.TempDir(), dest: newID(),
		objects: &hookedObjects{ObjectStore: store.NewObjectStore(filepath.Join(data, "storage"))}}
	s.reopen()
	t.Cleanup(func() { s.Close() })
	return s
}

func (s *sourceTest) reopen() {
	s.t.Helper()
	if s.Source != nil {
		s.Close()
	}
	source, err := OpenSource(s.t.Context(), s.data, s.dir, s.dest, s.objects, slog.New(slog.DiscardHandler))
	if err != nil {
		s.t.Fatal(err)
	}
	source.wait = func(context.Context, time.Duration) {}
	s.Source = source
}

// Confirm sends r from the configured destination.
func (s *sourceTest) Confirm(ctx context.Context, r Receipt) error {
	return s.Source.Confirm(ctx, s.dest, r)
}

func (s *sourceTest) write(name, content string) {
	s.t.Helper()
	p := filepath.Join(s.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sourceTest) scanOnce(outcome string) scanSummary {
	s.t.Helper()
	r := s.scan(s.t.Context())
	if r.outcome != outcome {
		s.t.Fatalf("scan = %+v, want outcome %s", r, outcome)
	}
	return r
}

func (s *sourceTest) row(name string) folderdb.SourceFile {
	s.t.Helper()
	row, err := s.state.queries.GetSourceFile(s.t.Context(), name)
	if err != nil {
		s.t.Fatalf("row of %s: %v", name, err)
	}
	return row
}

func (s *sourceTest) wantRow(name string, revision int64, listed bool, problem string) {
	s.t.Helper()
	row := s.row(name)
	if row.Revision != revision || row.Listed != listed || row.Problem != problem {
		s.t.Errorf("%s = revision %d, listed %v, problem %q, want %d, %v, %q",
			name, row.Revision, row.Listed, row.Problem, revision, listed, problem)
	}
}

func TestScanRecordsRevertedContentAsNewRevision(t *testing.T) {
	s := newSourceTest(t)
	for i, content := range []string{"X", "YY", "X"} {
		s.write("docs/a.txt", content)
		s.scanOnce("complete")
		s.wantRow("docs/a.txt", int64(i+1), true, "")
	}
	var history string
	if err := s.state.db.QueryRow(`SELECT group_concat(revision || ':' || object_id, ' ')
		FROM source_revisions WHERE path='docs/a.txt'`).Scan(&history); err != nil {
		t.Fatal(err)
	}
	if want := "1:" + idOf("X") + " 2:" + idOf("YY") + " 3:" + idOf("X"); history != want {
		t.Errorf("history = %q, want %q", history, want)
	}
}

func idOf(content string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(content))) }

func TestScanIgnoresTouchedFile(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "same")
	s.scanOnce("complete")
	when := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(s.dir, "a"), when, when); err != nil {
		t.Fatal(err)
	}
	if r := s.scanOnce("complete"); r.recorded != 0 {
		t.Errorf("recorded %d revisions after touching a file, want 0", r.recorded)
	}
	s.wantRow("a", 1, true, "")
	if got := s.row("a").MtimeNs; got != when.UnixNano() {
		t.Errorf("stored modification time = %d, want %d", got, when.UnixNano())
	}
}

func TestOnlyStartupScanFindsEditWithSameSizeAndTime(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "old")
	s.scanOnce("complete")
	when := time.Unix(0, s.row("a").MtimeNs)
	s.write("a", "new")
	if err := os.Chtimes(filepath.Join(s.dir, "a"), when, when); err != nil {
		t.Fatal(err)
	}
	s.scanOnce("complete")
	s.wantRow("a", 1, true, "")
	s.reopen()
	s.scanOnce("complete")
	s.wantRow("a", 2, true, "")
}

func TestStartupScanRestoresMissingObjectAndReportsCorruptOne(t *testing.T) {
	s := newSourceTest(t)
	s.write("missing", "first")
	s.write("corrupt", "second")
	s.scanOnce("complete")
	object := func(name string) string {
		id := s.row(name).ObjectID
		return filepath.Join(s.data, "storage", "objects", id[:2], id)
	}
	if err := os.Remove(object("missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object("corrupt"), []byte("damage"), 0600); err != nil {
		t.Fatal(err)
	}
	s.reopen()
	s.scanOnce("partial")
	s.wantRow("missing", 1, true, "")
	s.wantRow("corrupt", 1, true, problemObject)
	if err := s.objects.Verify(s.row("missing").ObjectID); err != nil {
		t.Errorf("object after the startup scan: %v", err)
	}
	if got, err := os.ReadFile(object("corrupt")); err != nil || string(got) != "damage" {
		t.Errorf("corrupt object = %q, %v, want it unchanged", got, err)
	}
}

func TestScanSkipsFileThatIsStillChanging(t *testing.T) {
	for _, when := range []string{"between observations", "during the copy"} {
		t.Run(when, func(t *testing.T) {
			s := newSourceTest(t)
			s.write("busy", "one")
			edit := func() { s.write("busy", "longer content") }
			if when == "during the copy" {
				s.objects.afterPut = edit
			} else {
				s.wait = func(context.Context, time.Duration) { edit() }
			}
			s.scanOnce("partial")
			s.wantRow("busy", 0, true, problemUnstable)

			s.objects.afterPut, s.wait = nil, func(context.Context, time.Duration) {}
			s.scanOnce("complete")
			s.wantRow("busy", 1, true, "")
		})
	}
}

// Many editors save by renaming a new file over the old one.
func TestScanDetectsReplacementDuringCopy(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	info, err := os.Stat(filepath.Join(s.dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	s.objects.afterPut = func() {
		s.write("new", "two")
		if err := os.Chtimes(filepath.Join(s.dir, "new"), info.ModTime(), info.ModTime()); err != nil {
			t.Error(err)
		}
		if err := os.Rename(filepath.Join(s.dir, "new"), filepath.Join(s.dir, "a")); err != nil {
			t.Error(err)
		}
	}
	s.scanOnce("partial")
	s.wantRow("a", 0, true, problemUnstable)
}

func TestScanWaitsOnceForAllChangedFiles(t *testing.T) {
	s := newSourceTest(t)
	var waits []time.Duration
	s.wait = func(_ context.Context, d time.Duration) { waits = append(waits, d) }
	s.write("a", "1")
	s.write("b", "2")
	s.scanOnce("complete")
	s.scanOnce("complete")
	if len(waits) != 1 || waits[0] != 2*time.Second {
		t.Errorf("waits = %v, want one of 2s", waits)
	}
}

func TestScanAppliesSizeLimit(t *testing.T) {
	s := newSourceTest(t)
	for name, size := range map[string]int64{"limit": MaxFileSize, "over": MaxFileSize + 1} {
		s.write(name, "")
		if err := os.Truncate(filepath.Join(s.dir, name), size); err != nil {
			t.Fatal(err)
		}
	}
	s.scanOnce("partial")
	s.wantRow("limit", 1, true, "")
	s.wantRow("over", 0, true, problemTooLarge)

	r := &reader{ctx: t.Context(), r: bytes.NewReader(make([]byte, 5)), left: 4}
	if _, err := io.Copy(io.Discard, r); err != errTooLarge {
		t.Errorf("reading past the limit = %v, want %v", err, errTooLarge)
	}
}

func TestScanCountsWhatItSkips(t *testing.T) {
	s := newSourceTest(t)
	s.write("kept", "1")
	s.write(".DS_Store", "2")
	s.write("docs/~$report.docx", "3")
	s.write("report.storgo-conflict-r3.pdf", "4")
	s.write("line\nbreak/inside", "5")
	if err := os.Symlink("kept", filepath.Join(s.dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("docs", filepath.Join(s.dir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(s.dir, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	r := s.scanOnce("partial")
	if r.files != 1 || r.ignored != 2 || r.unsupported != 2 || r.symlinks != 2 || r.special != 1 {
		t.Errorf("scan = %+v, want 1 file, 2 ignored, 2 unsupported, 2 symlinks, 1 special", r)
	}
	var rows int
	if err := s.state.db.QueryRow("SELECT count(*) FROM source_files").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("recorded files = %d, %v, want 1", rows, err)
	}
}

func TestDeletedFileKeepsItsRevisionNumber(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	if err := os.Remove(filepath.Join(s.dir, "a")); err != nil {
		t.Fatal(err)
	}
	s.scanOnce("complete")
	s.wantRow("a", 1, false, "")
	s.write("a", "one")
	s.scanOnce("complete")
	s.wantRow("a", 1, true, "")
	s.write("a", "changed")
	s.scanOnce("complete")
	s.wantRow("a", 2, true, "")
}

func TestScanUnlistsFileRemovedWhileWaiting(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	s.write("a", "changed")
	s.wait = func(context.Context, time.Duration) { os.Remove(filepath.Join(s.dir, "a")) }
	s.scanOnce("complete")
	s.wantRow("a", 1, false, "")
}

func TestFailedScanKeepsFilesListed(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	s.scanOnce("complete")
	if err := os.Rename(s.dir, s.dir+"-away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if r := s.scanOnce("failed"); r.first != "folder" {
		t.Errorf("first error = %q, want folder", r.first)
	}
	s.wantRow("a", 1, true, "")
}

func TestUnreadableEntriesStayListed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not limit root")
	}
	s := newSourceTest(t)
	s.write("dir/a", "one")
	s.write("dir0", "sorted right after dir/")
	s.write("file", "one")
	s.scanOnce("complete")
	for _, name := range []string{"dir", "file"} {
		p := filepath.Join(s.dir, name)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(p, 0700) })
	}
	s.reopen()
	if r := s.scanOnce("partial"); r.unreadableDirs != 1 {
		t.Errorf("unreadable directories = %d, want 1", r.unreadableDirs)
	}
	s.wantRow("dir/a", 1, true, problemUnreadable)
	s.wantRow("dir0", 1, true, "")
	s.wantRow("file", 1, true, problemUnreadable)
}

func TestCanceledScanIsInterrupted(t *testing.T) {
	s := newSourceTest(t)
	s.write("a", "one")
	ctx, cancel := context.WithCancel(t.Context())
	s.wait = func(context.Context, time.Duration) { cancel() }
	if r := s.scan(ctx); r.outcome != "interrupted" {
		t.Errorf("scan = %+v, want interrupted", r)
	}
	if !s.full {
		t.Error("an interrupted scan counted as the startup scan")
	}
}
