package node

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type countedConn struct {
	net.Conn
	closes atomic.Int32
}

func (c *countedConn) Close() error {
	c.closes.Add(1)
	return c.Conn.Close()
}

func TestCancelReplicationWhileWaitingForAck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, p := net.Pipe()
	defer p.Close()
	p.SetDeadline(time.Now().Add(5 * time.Second))
	conn := &countedConn{Conn: c}
	tr := transfer{
		nodeID: "node",
		store:  readerStore(t, 3),
		dial:   func(context.Context, string) (net.Conn, error) { return conn, nil },
	}
	done := make(chan error, 1)
	go func() {
		done <- tr.replicate(ctx, "peer", "id")
	}()
	if _, err := readMessage(p); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, p, 3); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected canceled push, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiting for acknowledgement after cancellation")
	}
	if got := conn.closes.Load(); got != 1 {
		t.Fatalf("connection closed %d times", got)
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

func TestReconcileAttemptsEachAddressOnce(t *testing.T) {
	a, b := testNode(t), testNode(t)
	id, err := a.Put(strings.NewReader("replica"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	attempts := make(chan int, 1)
	go func() {
		count := 0
		for {
			c, err := l.Accept()
			if err != nil {
				attempts <- count
				return
			}
			count++
			c.SetDeadline(time.Now().Add(5 * time.Second))
			b.transfers().serve(context.Background(), c)
			c.Close()
		}
	}()
	addr := l.Addr().String()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = a.Reconcile(ctx, id, []string{"invalid", addr, addr})
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected partial failure: %v", err)
	}
	l.Close()
	select {
	case n := <-attempts:
		if n != 1 {
			t.Fatalf("got %d attempts", n)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := b.store.Verify(id); err != nil {
		t.Fatal(err)
	}
}
