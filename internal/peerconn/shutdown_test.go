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
