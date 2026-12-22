package peerconn

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestListen(t *testing.T) {
	const addr = "127.0.0.1:0"
	if _, err := Listen(addr, nil); err == nil {
		t.Fatal("accepted nil handler")
	}
	echo := func(_ context.Context, rw io.ReadWriter) {
		var b [1]byte
		if _, err := io.ReadFull(rw, b[:]); err == nil {
			_, _ = rw.Write(b[:])
		}
	}
	l, err := Listen(addr, echo)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if !l.Ready() || l.Addr() == addr {
		t.Fatalf("listener not bound: %s", l.Addr())
	}
	if other, err := Listen(l.Addr(), echo); err == nil {
		other.Close()
		t.Fatal("bound the same address twice")
	}
	c, err := net.DialTimeout("tcp", l.Addr(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte{42}); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(c)
	if err != nil || len(b) != 1 || b[0] != 42 {
		t.Fatalf("reply = %v, %v", b, err)
	}
}
