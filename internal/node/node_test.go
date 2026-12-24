package node

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testNode(t testing.TB) *Node {
	t.Helper()
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := n.Close(); err != nil {
			t.Error(err)
		}
	})
	return n
}

func TestIdentityPersistsAndIsUnique(t *testing.T) {
	root := t.TempDir()
	a, err := LoadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadIdentity(root)
	if err != nil || a != b {
		t.Fatalf("identity changed: %q %v", b, err)
	}
	c, err := LoadIdentity(t.TempDir())
	if err != nil || a == c {
		t.Fatalf("different root: %q %v", c, err)
	}
}

func TestIdentityConcurrentInitialization(t *testing.T) {
	root := t.TempDir()
	const n = 16
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) { defer wg.Done(); ids[i], errs[i] = LoadIdentity(root) }(i)
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil || ids[i] != ids[0] {
			t.Fatalf("identity %d: %q %v", i, ids[i], errs[i])
		}
	}
}

func TestIdentityRejectsCorruptFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "node-id"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root); err == nil {
		t.Fatal("expected error")
	}
}

func TestNodesReplicateFetchAndRestart(t *testing.T) {
	rootA, rootB, rootC := t.TempDir(), t.TempDir(), t.TempDir()
	a, err := New(rootA, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(rootB, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(rootC, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	id, err := a.Put(strings.NewReader("distributed object"))
	if err != nil {
		t.Fatal(err)
	}
	peerID, err := a.PeerID(ctx, b.Addr())
	if err != nil || peerID != b.ID {
		t.Fatalf("peer: %q %v", peerID, err)
	}
	if err := a.Replicate(ctx, b.Addr(), id); err != nil {
		t.Fatal(err)
	}
	previousID := b.ID
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b, err = New(rootB, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.ID != previousID {
		t.Fatal("identity changed after restart")
	}
	if err := c.Fetch(ctx, b.Addr(), id); err != nil {
		t.Fatal(err)
	}
	r, err := c.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "distributed object" {
		t.Fatalf("read: %q %v", data, err)
	}
	if err := c.Fetch(ctx, b.Addr(), strings.Repeat("a", 64)); err == nil {
		t.Fatal("missing object accepted")
	}
}

func TestOfflinePeerAndClose(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := n.Addr()
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := n.PeerID(ctx, addr); err == nil {
		t.Fatal("expected offline error")
	}
}

func TestCloseDuringInboundTransfer(t *testing.T) {
	n := testNode(t)
	c, err := net.DialTimeout("tcp", n.Addr(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if err := writeMessage(c, message{Type: "put", ID: strings.Repeat("a", 64), Size: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, "short"); err != nil {
		t.Fatal(err)
	}

	// Wait for actual staging, so Close cannot race ahead of Accept.
	staging := filepath.Join(n.root, "storage", ".object-*")
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		files, err := filepath.Glob(staging)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("no transfer in progress")
		case <-tick.C:
		}
	}
	done := make(chan error, 1)
	go func() { done <- n.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("shutdown blocked")
	}
	if n.Ready() == nil {
		t.Fatal("closed node is ready")
	}
	entries, err := os.ReadDir(filepath.Join(n.root, "storage"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("incomplete cleanup: %v %v", entries, err)
	}
}

func TestMalformedFrameIsolated(t *testing.T) {
	n := testNode(t)
	c, err := net.DialTimeout("tcp", n.Addr(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Unsupported version with an empty payload.
	if _, err := c.Write([]byte{2, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("malformed frame: got %v, want EOF", err)
	}
	if err := n.Ready(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if id, err := n.PeerID(ctx, n.Addr()); err != nil || id != n.ID {
		t.Fatalf("hello after malformed frame: id = %q, err = %v", id, err)
	}
}

func TestReadyRequiresDataDirectory(t *testing.T) {
	n := testNode(t)
	if err := os.Rename(n.root, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if err := n.Ready(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ready without data directory: %v", err)
	}
}
