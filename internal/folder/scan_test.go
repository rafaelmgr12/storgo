package folder

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

type sourceTest struct {
	*Source
	t       *testing.T
	data    string
	dir     string
	objects *store.ObjectStore
}

func newSourceTest(t *testing.T) *sourceTest {
	t.Helper()
	data := t.TempDir()
	s := &sourceTest{t: t, data: data, dir: t.TempDir(),
		objects: store.NewObjectStore(filepath.Join(data, "storage"))}
	s.reopen()
	t.Cleanup(func() { s.Close() })
	return s
}

func (s *sourceTest) reopen() {
	s.t.Helper()
	if s.Source != nil {
		s.Close()
	}
	source, err := OpenSource(s.t.Context(), s.data, s.dir, s.objects)
	if err != nil {
		s.t.Fatal(err)
	}
	s.Source = source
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
