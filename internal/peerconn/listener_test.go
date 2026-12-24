package peerconn

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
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

func TestListenerShutdown(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"close", nil},
		{"accept failure", errAccept},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln := newTestListener()
			c, _ := pipe(t)
			started := make(chan context.Context, 1)
			interrupted := make(chan error, 1)
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			l := start(ln, func(ctx context.Context, rw io.ReadWriter) {
				started <- ctx
				_, err := rw.Read(make([]byte, 1))
				interrupted <- err
				<-release // Hold the handler past cancellation.
			})
			defer l.Close()
			defer unblock()

			deadline := time.After(5 * time.Second)
			results := make(chan error, 4)
			go func() { results <- l.Wait() }()
			ln.offer(t, c)
			var ctx context.Context
			select {
			case ctx = <-started:
			case <-deadline:
				t.Fatal("handler did not start")
			}
			if tc.want != nil {
				close(ln.incoming)
				select {
				case <-ln.closed:
				case <-deadline:
					t.Fatal("accept failure did not stop the listener")
				}
			}
			go func() { results <- l.Close() }()
			go func() { results <- l.Close() }()
			go func() { results <- l.Wait() }()
			select {
			case <-ctx.Done():
				if ctx.Err() != context.Canceled || l.Ready() {
					t.Fatalf("context = %v, ready = %v", ctx.Err(), l.Ready())
				}
			case <-deadline:
				t.Fatal("handler context still live")
			}
			select {
			case err := <-interrupted:
				if err == nil || c.closes.Load() != 1 {
					t.Fatalf("read error = %v, closes = %d", err, c.closes.Load())
				}
			case <-deadline:
				t.Fatal("read still blocked")
			}
			select {
			case err := <-results:
				t.Fatalf("returned before handler exit: %v", err)
			default:
			}
			unblock()
			for i := 0; i < 4; i++ {
				select {
				case err := <-results:
					if !errors.Is(err, tc.want) {
						t.Fatalf("shutdown = %v, want %v", err, tc.want)
					}
				case <-deadline:
					t.Fatal("shutdown did not complete")
				}
			}
			waitActive(t, l, 0)
		})
	}
}

// Model an Accept that succeeded just before Close but returned after it.
type lateListener struct {
	*testListener
	accepting chan struct{}
	conn      net.Conn
}

func (ln *lateListener) Accept() (net.Conn, error) {
	if ln.conn == nil {
		return nil, net.ErrClosed
	}
	close(ln.accepting)
	<-ln.closed
	c := ln.conn
	ln.conn = nil
	return c, nil
}

func TestAcceptRacingClose(t *testing.T) {
	c, _ := pipe(t)
	ln := &lateListener{newTestListener(), make(chan struct{}), c}
	l := start(ln, func(context.Context, io.ReadWriter) {
		t.Error("dispatched a connection after shutdown")
	})
	select {
	case <-ln.accepting:
	case <-time.After(5 * time.Second):
		l.Close()
		t.Fatal("accept loop did not start")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if !c.deadline.IsZero() || c.closes.Load() != 1 {
		t.Fatalf("late connection: deadline = %v, closes = %d", c.deadline, c.closes.Load())
	}
}
