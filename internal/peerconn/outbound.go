// Package peerconn manages TCP connection lifetimes for peer operations.
package peerconn

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const timeout = 30 * time.Second

// DialFunc returns a connection owned by the operation. It must honor ctx.
type DialFunc func(ctx context.Context, addr string) (net.Conn, error)

// DialTCP opens a TCP connection using the supplied dial budget.
func DialTCP(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// Exchange gives dialing and I/O a single 30-second budget. The callback
// borrows the stream only until it returns and must not close it.
func Exchange(ctx context.Context, addr string, dial DialFunc, fn func(io.ReadWriter) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := connect(ctx, addr, dial)
	if err != nil {
		return err
	}
	return run(ctx, c, fn)
}

// Transfer gives dialing and I/O separate 30-second budgets, both bounded
// by ctx. The callback borrows the stream under the same rules as Exchange.
func Transfer(ctx context.Context, addr string, dial DialFunc, fn func(io.ReadWriter) error) error {
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	c, err := connect(dialCtx, addr, dial)
	cancel()
	if err != nil {
		return err
	}
	return run(ctx, c, fn)
}

func connect(ctx context.Context, addr string, dial DialFunc) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := dial(ctx, addr)
	deadline, _ := ctx.Deadline()
	return c, operationError(ctx, deadline, err)
}

func run(ctx context.Context, c net.Conn, fn func(io.ReadWriter) error) error {
	closeConn := sync.OnceFunc(func() { _ = c.Close() })
	defer closeConn()
	if err := ctx.Err(); err != nil {
		return err
	}

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := c.SetDeadline(deadline); err != nil {
		return operationError(ctx, deadline, err)
	}
	stop := context.AfterFunc(ctx, closeConn)
	defer stop()
	return operationError(ctx, deadline, fn(c))
}

func operationError(ctx context.Context, deadline time.Time, err error) error {
	// Cancellation after a complete reply must not invalidate success.
	if err == nil {
		return nil
	}
	cause := ctx.Err()
	// The socket deadline can fire before the context timer runs.
	var netErr net.Error
	if cause == nil && !deadline.IsZero() && !time.Now().Before(deadline) &&
		errors.As(err, &netErr) && netErr.Timeout() {
		cause = context.DeadlineExceeded
	}
	if cause != nil && !errors.Is(err, cause) {
		return errors.Join(err, cause)
	}
	return err
}
