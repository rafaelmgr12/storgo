package peerconn

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// Deliver one Accept result at a time, independent of the OS listen backlog.
type testListener struct {
	incoming chan net.Conn
	closed   chan struct{}
}

func newTestListener() *testListener {
	return &testListener{incoming: make(chan net.Conn), closed: make(chan struct{})}
}

func (ln *testListener) Addr() net.Addr { return &net.TCPAddr{} }

func (ln *testListener) Accept() (net.Conn, error) {
	select {
	case c, ok := <-ln.incoming:
		if !ok {
			return nil, errAccept
		}
		return c, nil
	case <-ln.closed:
		return nil, net.ErrClosed
	}
}

var errAccept = errors.New("accept failed")

func (ln *testListener) Close() error {
	close(ln.closed)
	return nil
}

func (ln *testListener) offer(t *testing.T, c net.Conn) {
	t.Helper()
	select {
	case ln.incoming <- c:
	case <-time.After(5 * time.Second):
		t.Fatal("accept loop stalled")
	}
}

func waitActive(t *testing.T, l *Listener, want int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		l.mu.Lock()
		got := l.active
		l.mu.Unlock()
		if got == want {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("active connections = %d, want %d", got, want)
		}
	}
}

func TestAdmission(t *testing.T) {
	ln := newTestListener()
	started := make(chan context.Context, 35)
	l := start(ln, func(ctx context.Context, rw io.ReadWriter) {
		started <- ctx
		_, _ = io.Copy(io.Discard, rw)
	})
	defer l.Close()

	admit := func() net.Conn {
		t.Helper()
		c, peer := pipe(t)
		before := time.Now()
		ln.offer(t, c)
		select {
		case ctx := <-started:
			d, ok := ctx.Deadline()
			if !ok || d != c.deadline || d.Before(before.Add(30*time.Second)) || d.After(time.Now().Add(30*time.Second)) {
				t.Fatalf("handler deadline %v, socket deadline %v", d, c.deadline)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("handler did not start")
		}
		return peer
	}
	reject := func(setupErr error) {
		t.Helper()
		c, peer := pipe(t)
		c.deadlineErr = setupErr
		if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		ln.offer(t, c)
		if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("rejected connection: %v, want EOF", err)
		}
		if c.deadline.IsZero() != (setupErr == nil) {
			t.Fatalf("unexpected deadline %v for setup error %v", c.deadline, setupErr)
		}
		select {
		case <-started:
			t.Fatal("rejected connection reached handler")
		default:
		}
	}

	first := admit()
	for i := 1; i < 32; i++ {
		admit()
	}
	reject(nil)
	waitActive(t, l, 32)
	first.Close()
	waitActive(t, l, 31)
	reject(errors.New("cannot set deadline"))
	waitActive(t, l, 31)
	admit()
	waitActive(t, l, 32)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	waitActive(t, l, 0)
}
