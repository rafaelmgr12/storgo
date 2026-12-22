package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/store"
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

func TestFetchRejectsTruncatedObject(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := l.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("complete"))
	id := hex.EncodeToString(sum[:])
	done := make(chan error, 1)
	send := func(payload string) {
		c, err := l.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		if err := c.SetDeadline(deadline); err != nil {
			done <- err
			return
		}
		if _, err := readMessage(c); err != nil {
			done <- err
			return
		}
		if err := writeMessage(c, message{Type: "object", ID: id, Size: 8}); err != nil {
			done <- err
			return
		}
		_, err = io.WriteString(c, payload)
		done <- err
	}
	go send("short")
	if err := n.Fetch(ctx, l.Addr().String(), id); err == nil {
		t.Fatal("truncated object accepted")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	short := sha256.Sum256([]byte("short"))
	for _, key := range []string{id, hex.EncodeToString(short[:])} {
		if _, err := n.Get(key); !errors.Is(err, store.ErrObjectNotFound) {
			t.Fatalf("partial %s: %v", key, err)
		}
	}
	go send("complete")
	if err := n.Fetch(ctx, l.Addr().String(), id); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := n.store.Verify(id); err != nil {
		t.Fatal(err)
	}
}

func TestCancellationInterruptsPeerRead(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ready := make(chan struct{})
	finish := make(chan struct{})
	go func() {
		c, err := l.Accept()
		if err != nil {
			close(ready)
			return
		}
		defer c.Close()
		close(ready)
		<-finish
	}()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := n.PeerID(ctx, l.Addr().String()); result <- err }()
	<-ready
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected cancellation error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("operation did not stop")
	}
	close(finish)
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
	actual := sha256.Sum256([]byte("bad"))
	for _, key := range []string{strings.Repeat("a", 64), hex.EncodeToString(actual[:])} {
		if _, err := n.Get(key); !errors.Is(err, store.ErrObjectNotFound) {
			t.Fatalf("wrong hash %s: %v", key, err)
		}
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

func TestReplicationRequiresMatchingAck(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	id, err := n.Put(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err == nil {
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			var m message
			m, err = readMessage(c)
			if err == nil && (m.Type != "put" || m.Size != 0 || m.ID != id) {
				err = errors.New("unexpected empty object header")
			}
			if err == nil {
				err = writeMessage(c, message{Type: "ok", ID: strings.Repeat("0", 64)})
			}
		}
		done <- err
	}()
	if err := n.Replicate(ctx, l.Addr().String(), id); err == nil {
		t.Fatal("accepted wrong ID")
	}
	if got := n.ReplicationStats(); got != (ReplicationStats{Failures: 1}) {
		t.Fatalf("wrong acknowledgement counted as %+v", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
