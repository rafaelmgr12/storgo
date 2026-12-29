package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/identity"
)

// TestMain lets the test binary act as storgod, so that these tests run and
// restart real processes without building another binary.
func TestMain(m *testing.M) {
	if os.Getenv("STORGO_TEST_AS_MAIN") != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// folderPair holds the settings that survive a restart of either node.
type folderPair struct {
	t                        *testing.T
	rootA, rootB, dirA, dirB string
	idA, idB                 string
	a, b                     *binaryNode
}

func newFolderPair(t *testing.T) *folderPair {
	t.Helper()
	for _, name := range []string{"PUBLISH_CATALOG", "PULL_FROM", "PULL_ID", "SYNC_SOURCE", "SYNC_TO_ID", "SYNC_DEST", "SYNC_FROM", "SYNC_FROM_ID"} {
		t.Setenv("STORGO_"+name, "")
	}
	p := &folderPair{t: t, rootA: t.TempDir(), rootB: t.TempDir(), dirA: t.TempDir(), dirB: t.TempDir()}
	for root, id := range map[string]*string{p.rootA: &p.idA, p.rootB: &p.idB} {
		var err error
		if *id, err = identity.Load(root); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p *folderPair) startA() {
	p.t.Helper()
	p.a = startWithOptions(p.t, os.Args[0], p.rootA, io.Discard, "STORGO_TEST_AS_MAIN=1",
		"STORGO_SYNC_SOURCE="+p.dirA, "STORGO_SYNC_TO_ID="+p.idB)
}

func (p *folderPair) startB() {
	p.t.Helper()
	p.b = startWithOptions(p.t, os.Args[0], p.rootB, io.Discard, "STORGO_TEST_AS_MAIN=1",
		"STORGO_SYNC_DEST="+p.dirB, "STORGO_SYNC_FROM="+p.a.peer, "STORGO_SYNC_FROM_ID="+p.idA)
}

// restart gives A a new scan and B a new cycle without waiting 30 seconds.
func (p *folderPair) restart() {
	p.t.Helper()
	p.a.stop(p.t)
	p.restartB()
}

// restartB starts A, which must be stopped, and gives B a new cycle.
func (p *folderPair) restartB() {
	p.t.Helper()
	p.b.stop(p.t)
	p.startA()
	p.waitFor(p.a, "a finished scan", func(s folder.Status) bool { return s.ScannedAt != nil })
	p.startB()
}

func (p *folderPair) waitFor(n *binaryNode, what string, ok func(folder.Status) bool) folder.Status {
	p.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		raw := n.request(p.t, "GET", "/sync/status", nil, 200)
		var st folder.Status
		if err := json.Unmarshal(raw, &st); err != nil {
			p.t.Fatal(err)
		}
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("timed out waiting for %s: %s", what, raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *folderPair) waitForState(state string, revision int64) folder.Status {
	p.t.Helper()
	return p.waitFor(p.a, fmt.Sprintf("%s at revision %d", state, revision), func(s folder.Status) bool {
		return len(s.Files) == 1 && s.Files[0].State == state && s.Files[0].Revision == revision
	})
}

func write(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func wantFolder(t *testing.T, dir string, want map[string][]byte) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want)+1 { // .storgo
		t.Errorf("folder has %v, want %d files", entries, len(want))
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || sha256.Sum256(got) != sha256.Sum256(content) {
			t.Errorf("%s has %d bytes, %v, want the %d expected ones", name, len(got), err, len(content))
		}
	}
}

// pdf returns a small valid document with one page that shows text.
func pdf(text string) []byte {
	var b bytes.Buffer
	stream := fmt.Sprintf("BT /F1 24 Tf 72 720 Td (%s) Tj ET", text)
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	var offsets []int
	for i, object := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

func TestFolderSyncAfterOutageAndConflict(t *testing.T) {
	p := newFolderPair(t)
	first, second, local := pdf("first"), pdf("second"), pdf("edited on B")

	// B is off while A saves the file and restarts.
	write(t, p.dirA, "report.pdf", first)
	p.startA()
	p.waitForState("waiting", 1)
	p.a.stop(t)
	p.startA()
	if st := p.waitFor(p.a, "a finished scan", func(s folder.Status) bool { return s.ScannedAt != nil }); st.AllSaved || st.Files[0].State != "waiting" {
		t.Errorf("status without B = %+v, want one waiting file", st)
	}
	p.startB()
	st := p.waitForState("saved", 1)
	if !st.AllSaved || st.Files[0].SavedAt == nil {
		t.Errorf("status = %+v, want everything saved", st)
	}
	wantFolder(t, p.dirB, map[string][]byte{"report.pdf": first})

	// Both sides edit the file.
	write(t, p.dirB, "report.pdf", local)
	write(t, p.dirA, "report.pdf", second)
	p.restart()
	p.waitForState("conflict", 2)
	both := map[string][]byte{"report.pdf": local, "report.storgo-conflict-r2.pdf": second}
	wantFolder(t, p.dirB, both)
	p.restart()
	p.waitFor(p.b, "a cycle after the restart", func(s folder.Status) bool { return s.ScannedAt != nil })
	wantFolder(t, p.dirB, both)

	// Deletions stay on the side where they happen.
	if err := os.Remove(filepath.Join(p.dirA, "report.pdf")); err != nil {
		t.Fatal(err)
	}
	p.restart()
	if st := p.waitFor(p.a, "a finished scan", func(s folder.Status) bool { return s.ScannedAt != nil }); len(st.Files) != 0 {
		t.Errorf("status lists a deleted file: %+v", st.Files)
	}
	p.waitFor(p.b, "a cycle after the deletion", func(s folder.Status) bool { return s.ScannedAt != nil })
	wantFolder(t, p.dirB, both)
}

func TestFolderSyncReportsFailedWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not limit root")
	}
	p := newFolderPair(t)
	write(t, p.dirA, "report.pdf", pdf("first"))
	p.startA()
	p.waitForState("waiting", 1)
	p.startB()
	p.waitForState("saved", 1)

	write(t, p.dirA, "report.pdf", pdf("second"))
	if err := os.Chmod(p.dirB, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p.dirB, 0700) })
	p.restart()
	st := p.waitForState("blocked", 2)
	if f := st.Files[0]; f.Reason != "permission" || f.SavedRevision != 1 || st.AllSaved {
		t.Errorf("status = %+v, want revision 2 blocked by permissions", st)
	}
	wantFolder(t, p.dirB, map[string][]byte{"report.pdf": pdf("first")})

	if err := os.Chmod(p.dirB, 0700); err != nil {
		t.Fatal(err)
	}
	p.restart()
	p.waitForState("saved", 2)
	wantFolder(t, p.dirB, map[string][]byte{"report.pdf": pdf("second")})
}

func TestRestoredSourceGetsItsReceiptsAgain(t *testing.T) {
	p := newFolderPair(t)
	write(t, p.dirA, "report.pdf", pdf("first"))
	p.startA()
	p.waitForState("waiting", 1)
	p.a.stop(t)
	backup := filepath.Join(t.TempDir(), "data")
	if err := os.CopyFS(backup, os.DirFS(p.rootA)); err != nil {
		t.Fatal(err)
	}
	p.startA()
	p.startB()
	p.waitForState("saved", 1)

	// The backup is older than the receipt.
	p.a.stop(t)
	p.rootA = backup
	p.restartB()
	if st := p.waitForState("saved", 1); !st.AllSaved {
		t.Errorf("status = %+v, want everything saved", st)
	}
	wantFolder(t, p.dirB, map[string][]byte{"report.pdf": pdf("first")})
}

func TestNewDestinationMustConfirmEveryFile(t *testing.T) {
	p := newFolderPair(t)
	write(t, p.dirA, "report.pdf", pdf("first"))
	p.startA()
	p.waitForState("waiting", 1)
	p.startB()
	p.waitForState("saved", 1)
	p.b.stop(t)
	p.a.stop(t)

	first, second := *p, newFolderPair(t)
	p.idB, p.rootB, p.dirB = second.idB, second.rootB, second.dirB
	p.startA()
	if st := p.waitFor(p.a, "a finished scan", func(s folder.Status) bool { return s.ScannedAt != nil }); st.AllSaved || st.Files[0].State != "waiting" {
		t.Errorf("status before the new destination started = %+v, want one waiting file", st)
	}
	p.startB()
	p.waitForState("saved", 1)
	wantFolder(t, p.dirB, map[string][]byte{"report.pdf": pdf("first")})
	p.b.stop(t)
	p.a.stop(t)

	// The first destination already has the file and confirms it again.
	p.idB, p.rootB, p.dirB = first.idB, first.rootB, first.dirB
	p.startA()
	p.waitForState("waiting", 1)
	p.startB()
	p.waitForState("saved", 1)
}

// Opt in with the same two binaries as TestBinaryCompatibility.
func TestFolderCompatibility(t *testing.T) {
	base, candidate := os.Getenv("STORGO_BASELINE_BIN"), os.Getenv("STORGO_CANDIDATE_BIN")
	if base == "" || candidate == "" {
		t.Skip("set STORGO_BASELINE_BIN and STORGO_CANDIDATE_BIN")
	}

	t.Run("new destination, old source", func(t *testing.T) {
		p := newFolderPair(t)
		a := startBinary(t, base, p.rootA)
		b := startWithOptions(t, candidate, p.rootB, io.Discard,
			"STORGO_SYNC_DEST="+p.dirB, "STORGO_SYNC_FROM="+a.peer, "STORGO_SYNC_FROM_ID="+p.idA)
		st := p.waitFor(b, "the first cycle", func(s folder.Status) bool { return s.LastError != "" })
		if st.LastError != "unavailable" || st.AllSaved {
			t.Errorf("status = %+v, want an unavailable source", st)
		}
		wantFolder(t, p.dirB, nil)
		copyObject(t, a, b)
		copyObject(t, b, a)
	})

	t.Run("new source, old puller", func(t *testing.T) {
		p := newFolderPair(t)
		private := []byte("only in the folder")
		write(t, p.dirA, "private.txt", private)
		a := startWithOptions(t, candidate, p.rootA, io.Discard, "STORGO_PUBLISH_CATALOG=true",
			"STORGO_SYNC_SOURCE="+p.dirA, "STORGO_SYNC_TO_ID="+p.idB)
		p.waitFor(a, "the first scan", func(s folder.Status) bool { return s.ScannedAt != nil })
		data := []byte("selected")
		id := fmt.Sprintf("%x", sha256.Sum256(data))
		a.request(t, "POST", "/objects", data, 201)
		a.request(t, "PUT", "/catalog/"+id, nil, 200)

		b, cycle := startPullBinary(t, base, p.rootB, a)
		if cycle.Outcome != "complete" || cycle.Advertised != 1 || cycle.Received != 1 {
			t.Errorf("cycle = %+v, want only the selected object", cycle)
		}
		b.request(t, "GET", fmt.Sprintf("/objects/%x", sha256.Sum256(private)), nil, 404)
		copyObject(t, a, b)
		copyObject(t, b, a)

		// An older binary opens the same data once the settings are gone.
		a.stop(t)
		old := startBinary(t, base, p.rootA)
		if got := old.request(t, "GET", "/objects/"+id, nil, 200); !bytes.Equal(got, data) {
			t.Error("the rollback changed an object")
		}
	})
}

func copyObject(t *testing.T, from, to *binaryNode) {
	t.Helper()
	data := []byte("from " + from.id)
	id := fmt.Sprintf("%x", sha256.Sum256(data))
	from.request(t, "POST", "/objects", data, 201)
	from.request(t, "POST", "/replicate/"+id+"?peer="+to.peer, nil, 200)
	if got := to.request(t, "GET", "/objects/"+id, nil, 200); !bytes.Equal(got, data) {
		t.Error("replication changed the object")
	}
}
