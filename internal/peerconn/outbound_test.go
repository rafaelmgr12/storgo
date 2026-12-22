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

func pipe(t *testing.T) *trackedConn {
	t.Helper()
	c, peer := net.Pipe()
	tracked := &trackedConn{Conn: c}
	t.Cleanup(func() {
		peer.Close()
		if got := tracked.closes.Load(); got != 1 {
			t.Errorf("closed %d times, want exactly once", got)
		}
	})
	return tracked
}

func TestDeadlineSetupFailure(t *testing.T) {
	c := pipe(t)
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
