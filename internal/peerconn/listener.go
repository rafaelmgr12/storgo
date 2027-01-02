package peerconn

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const maxInbound = 32

// Handler borrows one stream until it returns. It must honor cancellation
// and must not call Close or Wait on its own listener.
type Handler func(context.Context, io.ReadWriter)

// KeyHandler is a Handler that also gets the fingerprint of the peer's key.
// The peer proved that it holds the key, but not that it may do anything.
type KeyHandler func(ctx context.Context, fingerprint string, rw io.ReadWriter)

// Listener owns the accept loop and all admitted connections.
type Listener struct {
	ln       net.Listener
	cancel   context.CancelFunc
	stopOnce sync.Once
	wg       sync.WaitGroup
	err      error

	mu      sync.Mutex
	stopped bool
	active  int
	keys    map[*tls.Conn]string // Connections inside a KeyHandler.
}

// Listen binds synchronously and starts accepting TCP connections.
func Listen(addr string, handle Handler) (*Listener, error) {
	if handle == nil {
		return nil, errors.New("nil peer handler")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return start(ln, handle), nil
}

// ListenTLS is like Listen, but accepts only TLS connections from peers that
// prove their key. It accepts any key, because a new device must be able to
// pair. The handler decides what each key may do.
func ListenTLS(addr string, c *Credentials, handle KeyHandler) (*Listener, error) {
	if c == nil || handle == nil {
		return nil, errors.New("nil peer credentials or handler")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return startTLS(ln, c, handle), nil
}

func startTLS(ln net.Listener, c *Credentials, handle KeyHandler) *Listener {
	config := c.config(func(string) error { return nil })
	l := newListener(ln)
	l.run(func(ctx context.Context, conn net.Conn) { l.serveTLS(ctx, tls.Server(conn, config), handle) })
	return l
}

func (l *Listener) serveTLS(ctx context.Context, conn *tls.Conn, handle KeyHandler) {
	_ = run(ctx, conn, func(rw io.ReadWriter) error {
		if err := handshake(ctx, conn); err != nil {
			return err
		}
		key, err := peerKey(conn.ConnectionState())
		if err != nil {
			return err
		}
		// Register first, so that CloseKey finds every connection whose handler
		// could have seen the key as accepted.
		l.mu.Lock()
		l.keys[conn] = key
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			delete(l.keys, conn)
			l.mu.Unlock()
		}()
		handle(ctx, key, rw)
		return nil
	})
}

// CloseKey closes the open connections of one key. It does not wait for their
// handlers and does not refuse new connections.
func (l *Listener) CloseKey(fingerprint string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for conn, key := range l.keys {
		if key == fingerprint {
			// Skip the TLS closing message, which could wait for the peer.
			_ = conn.NetConn().Close()
		}
	}
}

func start(ln net.Listener, handle Handler) *Listener {
	l := newListener(ln)
	l.run(func(ctx context.Context, conn net.Conn) {
		// A failed deadline or a bad exchange affects only this stream.
		_ = run(ctx, conn, func(rw io.ReadWriter) error {
			handle(ctx, rw)
			return nil
		})
	})
	return l
}

func newListener(ln net.Listener) *Listener {
	return &Listener{ln: ln, keys: make(map[*tls.Conn]string)}
}

func (l *Listener) run(serve func(context.Context, net.Conn)) {
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	// Keep Wait blocked while the accept loop can register new workers.
	l.wg.Add(1)
	go l.accept(ctx, serve)
}

// Addr returns the bound address, including the assigned port.
func (l *Listener) Addr() string { return l.ln.Addr().String() }

// Ready reports whether the listener is still accepting connections.
func (l *Listener) Ready() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.stopped
}

func (l *Listener) accept(ctx context.Context, serve func(context.Context, net.Conn)) {
	defer l.wg.Done()
	for {
		c, err := l.ln.Accept()
		if err != nil {
			l.stop(err)
			return
		}
		deadline := time.Now().Add(timeout)
		l.mu.Lock()
		if l.stopped || l.active >= maxInbound {
			l.mu.Unlock()
			_ = c.Close()
			continue
		}
		l.active++
		l.wg.Add(1)
		// The parent context tracks each socket for shutdown.
		call, cancel := context.WithDeadline(ctx, deadline)
		l.mu.Unlock()

		go func() {
			defer l.release()
			defer cancel()
			serve(call, c)
		}()
	}
}

func (l *Listener) release() {
	l.mu.Lock()
	l.active--
	l.mu.Unlock()
	l.wg.Done()
}

func (l *Listener) stop(err error) {
	l.stopOnce.Do(func() {
		l.mu.Lock()
		l.stopped = true
		l.mu.Unlock()
		l.err = err
		l.cancel()
		_ = l.ln.Close()
	})
}

// Close stops admission, interrupts active I/O and waits for all handlers.
func (l *Listener) Close() error {
	l.stop(nil)
	return l.Wait()
}

// Wait waits for shutdown without initiating it. All callers see the same
// terminal accept error, or nil if Close initiated shutdown.
func (l *Listener) Wait() error {
	l.wg.Wait()
	return l.err
}
