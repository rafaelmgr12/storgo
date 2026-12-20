package node

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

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

func TestNodeRejectsWrongHash(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	c, err := net.DialTimeout("tcp", n.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := writeMessage(c, message{Type: "put", ID: strings.Repeat("a", 64), Size: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, "bad"); err != nil {
		t.Fatal(err)
	}
	m, err := readMessage(c)
	if err != nil || m.Type != "error" {
		t.Fatalf("response %+v, %v", m, err)
	}
	if _, err := n.Get(strings.Repeat("a", 64)); err == nil {
		t.Fatal("invalid object stored")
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
