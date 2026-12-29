package node

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/identity"
)

// logBuffer collects the JSON logs of a node while it runs.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func loadID(t *testing.T, root string) string {
	t.Helper()
	id, err := identity.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func startNode(t *testing.T, root string, opts Options) *Node {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	n, err := NewWithOptions(t.Context(), root, "127.0.0.1:0", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return n
}

func TestFolderSyncOptions(t *testing.T) {
	parent := t.TempDir()
	root, folder := filepath.Join(parent, "data"), filepath.Join(parent, "sync")
	for _, dir := range []string{root, folder, filepath.Join(root, "inner")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file, link := filepath.Join(parent, "file"), filepath.Join(parent, "link")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "inner"), link); err != nil {
		t.Fatal(err)
	}
	local, peer := loadID(t, root), strings.Repeat("a", 64)

	source := Options{SyncSource: folder, SyncToID: peer}
	dest := Options{SyncDest: folder, SyncFrom: "127.0.0.1:1", SyncFromID: peer}
	for name, opts := range map[string]Options{
		"source without destination ID": {SyncSource: folder},
		"destination ID without source": {SyncToID: peer},
		"malformed destination ID":      {SyncSource: folder, SyncToID: "abc"},
		"local destination ID":          {SyncSource: folder, SyncToID: local},
		"destination without source":    {SyncDest: folder},
		"destination without address":   {SyncDest: folder, SyncFromID: peer},
		"destination without source ID": {SyncDest: folder, SyncFrom: "127.0.0.1:1"},
		"source address without folder": {SyncFrom: "127.0.0.1:1", SyncFromID: peer},
		"invalid source address":        {SyncDest: folder, SyncFrom: "127.0.0.1", SyncFromID: peer},
		"local source ID":               {SyncDest: folder, SyncFrom: "127.0.0.1:1", SyncFromID: local},
		"both roles": {SyncSource: folder, SyncToID: peer,
			SyncDest: folder, SyncFrom: "127.0.0.1:1", SyncFromID: peer},
		"missing folder":           {SyncSource: filepath.Join(parent, "none"), SyncToID: peer},
		"file as folder":           {SyncSource: file, SyncToID: peer},
		"data directory":           {SyncSource: root, SyncToID: peer},
		"folder contains the data": {SyncSource: parent, SyncToID: peer},
		"folder inside the data":   {SyncSource: filepath.Join(root, "inner"), SyncToID: peer},
		"link into the data":       {SyncSource: link, SyncToID: peer},
	} {
		t.Run(name, func(t *testing.T) {
			if err := opts.validateSync(root, local); err == nil {
				t.Errorf("accepted %+v", opts)
			}
		})
	}
	for name, opts := range map[string]Options{"off": {}, "source": source, "destination": dest} {
		if err := opts.validateSync(root, local); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewWithOptions(t.Context(), root, "127.0.0.1:0", Options{SyncToID: peer}); err == nil {
		t.Error("started with an incomplete role")
	}
}

func TestNodeWithoutRoleCreatesNoFolderState(t *testing.T) {
	root := t.TempDir()
	n := startNode(t, root, Options{})
	if n.folder.done != nil {
		t.Error("started a folder goroutine without a role")
	}
	if _, err := os.Stat(filepath.Join(root, "folder.db")); !os.IsNotExist(err) {
		t.Errorf("folder.db: %v, want it missing", err)
	}
}

func TestFolderReachesDestination(t *testing.T) {
	rootA, rootB, dirA, dirB := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	idA, idB := loadID(t, rootA), loadID(t, rootB)
	name := "private-name.txt"
	if err := os.WriteFile(filepath.Join(dirA, name), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	var logs logBuffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	a := startNode(t, rootA, Options{SyncSource: dirA, SyncToID: idB, Logger: logger})
	eventually(t, "the first scan", func() bool { return strings.Contains(logs.String(), "folder_scan") })
	b := startNode(t, rootB, Options{SyncDest: dirB, SyncFrom: a.Addr(), SyncFromID: idA, Logger: logger})
	eventually(t, "the first cycle", func() bool { return strings.Contains(logs.String(), "folder_cycle") })

	if got, err := os.ReadFile(filepath.Join(dirB, name)); err != nil || string(got) != "content" {
		t.Errorf("delivered file = %q, %v, want the content", got, err)
	}
	if err := b.Ready(); err != nil {
		t.Errorf("Ready() = %v", err)
	}
	text := logs.String()
	for _, want := range []string{`"recorded":1`, `"saved":1`, `"receipts":1`, `"outcome":"complete"`} {
		if !strings.Contains(text, want) {
			t.Errorf("logs lack %s: %s", want, text)
		}
	}
	object, err := a.Put(strings.NewReader("content"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-name", dirA, dirB, idA, idB, object, a.Addr()} {
		if strings.Contains(text, secret) {
			t.Errorf("logs contain %q: %s", secret, text)
		}
	}
}

func TestUnavailableSourceKeepsNodeReady(t *testing.T) {
	rootB := t.TempDir()
	other := startNode(t, t.TempDir(), Options{}) // It has no folder role.
	var logs logBuffer
	b := startNode(t, rootB, Options{SyncDest: t.TempDir(), SyncFrom: other.Addr(), SyncFromID: other.ID,
		Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
	eventually(t, "the first cycle", func() bool { return strings.Contains(logs.String(), "folder_cycle") })
	if text := logs.String(); !strings.Contains(text, `"outcome":"unavailable"`) || !strings.Contains(text, `"first_error":"unavailable"`) {
		t.Errorf("logs = %s, want an unavailable source", text)
	}
	if err := b.Ready(); err != nil {
		t.Errorf("Ready() = %v", err)
	}
}

func TestCloseInterruptsFolderSync(t *testing.T) {
	closeSoon := func(t *testing.T, n *Node) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- n.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Close() = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Close did not return")
		}
	}
	t.Run("scan", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0600); err != nil {
			t.Fatal(err)
		}
		// A changed file keeps the scan waiting for two seconds.
		closeSoon(t, startNode(t, t.TempDir(), Options{SyncSource: dir, SyncToID: strings.Repeat("a", 64)}))
	})
	t.Run("request", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		n := startNode(t, t.TempDir(), Options{SyncDest: t.TempDir(), SyncFrom: l.Addr().String(), SyncFromID: strings.Repeat("a", 64)})
		c, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := io.ReadFull(c, make([]byte, 5)); err != nil {
			t.Fatal(err)
		}
		closeSoon(t, n)
	})
}

func TestFailedStartReleasesFolderDatabase(t *testing.T) {
	root, dir, peer := t.TempDir(), t.TempDir(), strings.Repeat("a", 64)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if _, err := NewWithOptions(t.Context(), root, busy.Addr().String(), Options{SyncSource: dir, SyncToID: peer}); err == nil {
		t.Fatal("started on a port in use")
	}
	// The database keeps its role, so the other one must fail.
	if _, err := NewWithOptions(t.Context(), root, "127.0.0.1:0", Options{SyncDest: dir, SyncFrom: "127.0.0.1:1", SyncFromID: peer}); err == nil {
		t.Fatal("opened the database of another role")
	}
	if err := startNode(t, root, Options{SyncSource: dir, SyncToID: peer}).Close(); err != nil {
		t.Errorf("Close() = %v", err)
	}
}
