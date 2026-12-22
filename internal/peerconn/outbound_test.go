package peerconn

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

type trackedConn struct {
	net.Conn
	deadline    time.Time
	deadlineErr error
	closes      atomic.Int32
}

func (c *trackedConn) SetDeadline(d time.Time) error {
	c.deadline = d
	if c.deadlineErr != nil {
		return c.deadlineErr
	}
	return c.Conn.SetDeadline(d)
}

func (c *trackedConn) Close() error {
	c.closes.Add(1)
	return c.Conn.Close()
}

func pipe(t *testing.T) (*trackedConn, net.Conn) {
	t.Helper()
	c, peer := net.Pipe()
	tracked := &trackedConn{Conn: c}
	t.Cleanup(func() {
		peer.Close()
		if got := tracked.closes.Load(); got != 1 {
			t.Errorf("closed %d times, want exactly once", got)
		}
	})
	return tracked, peer
}

func TestDeadlineSetupFailure(t *testing.T) {
	c, _ := pipe(t)
	c.deadlineErr = errors.New("deadline unavailable")
	dial := func(context.Context, string) (net.Conn, error) { return c, nil }
	err := Exchange(context.Background(), "peer", dial, func(io.ReadWriter) error {
		t.Fatal("callback ran without a deadline")
		return nil
	})
	if !errors.Is(err, c.deadlineErr) {
		t.Fatalf("lost setup error: %v", err)
	}
}

func TestSocketDeadlineBeforeContextTimer(t *testing.T) {
	err := operationError(context.Background(), time.Now().Add(-time.Second), os.ErrDeadlineExceeded)
	if !errors.Is(err, os.ErrDeadlineExceeded) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected both deadline errors, got %v", err)
	}
}

func TestOutboundDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name           string
		do             func(context.Context, string, DialFunc, func(io.ReadWriter) error) error
		parent, shared bool
	}{
		{"message", Exchange, false, true},
		{"object", Transfer, false, false},
		{"message with earlier deadline", Exchange, true, true},
		{"object with earlier deadline", Transfer, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.parent {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
			}

			var c *trackedConn
			var dialDeadline, connected time.Time
			start := time.Now()
			dial := func(ctx context.Context, addr string) (net.Conn, error) {
				dialDeadline, _ = ctx.Deadline()
				c, _ = pipe(t)
				connected = time.Now()
				return c, nil
			}
			err := tc.do(ctx, "peer", dial, func(io.ReadWriter) error {
				if c.deadline.IsZero() {
					t.Fatal("callback started before setting the I/O deadline")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if parent, ok := ctx.Deadline(); ok {
				if !dialDeadline.Equal(parent) || !c.deadline.Equal(parent) {
					t.Fatalf("dial %v, I/O %v, want parent %v", dialDeadline, c.deadline, parent)
				}
				return
			}
			const budget = 30 * time.Second
			if dialDeadline.Before(start.Add(budget)) || dialDeadline.After(connected.Add(budget)) {
				t.Fatalf("unexpected dial deadline: %v", dialDeadline)
			}
			if tc.shared {
				if !c.deadline.Equal(dialDeadline) {
					t.Fatal("message deadline changed after dialing")
				}
			} else if c.deadline.Before(connected.Add(budget)) || c.deadline.After(time.Now().Add(budget)) {
				t.Fatalf("expected fresh I/O budget, got %v", c.deadline.Sub(connected))
			}
		})
	}
}

func TestCancelDial(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dial := func(dialCtx context.Context, addr string) (net.Conn, error) {
		cancel()
		if !errors.Is(dialCtx.Err(), context.Canceled) {
			t.Fatal("dial did not receive caller cancellation")
		}
		return nil, net.ErrClosed
	}
	unexpected := func(io.ReadWriter) error {
		t.Fatal("started I/O after canceled dial")
		return nil
	}
	err := Transfer(ctx, "peer", dial, unexpected)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, net.ErrClosed) {
		t.Fatalf("lost cancellation or dial error: %v", err)
	}

	err = Exchange(ctx, "peer", func(context.Context, string) (net.Conn, error) {
		t.Fatal("dialed with an already canceled context")
		return nil, nil
	}, unexpected)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestCancelBlockedIO(t *testing.T) {
	for _, direction := range []string{"read", "write"} {
		t.Run(direction, func(t *testing.T) {
			c, peer := pipe(t)
			if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dial := func(context.Context, string) (net.Conn, error) { return c, nil }
			done := make(chan error, 1)
			go func() {
				done <- Transfer(ctx, "peer", dial, func(rw io.ReadWriter) error {
					var b [2]byte
					if direction == "read" {
						_, err := io.ReadFull(rw, b[:])
						return err
					}
					_, err := rw.Write(b[:])
					return err
				})
			}()

			// net.Pipe has no buffer. Exchange one byte to prove that I/O
			// started, leaving the second byte outstanding until cancellation.
			var b [1]byte
			var err error
			if direction == "read" {
				_, err = peer.Write(b[:])
			} else {
				_, err = peer.Read(b[:])
			}
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("lost cancellation or pipe error: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cancellation did not unblock I/O")
			}
		})
	}
}

func TestCompletedExchangeSurvivesCancellation(t *testing.T) {
	c, _ := pipe(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dial := func(context.Context, string) (net.Conn, error) { return c, nil }
	err := Exchange(ctx, "peer", dial, func(io.ReadWriter) error {
		// Race the cancellation callback with deferred cleanup.
		cancel()
		return nil
	})
	if err != nil {
		t.Fatalf("lost completed reply: %v", err)
	}
}
