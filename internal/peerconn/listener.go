package peerconn

import (
	"context"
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

func start(ln net.Listener, handle Handler) *Listener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{ln: ln, cancel: cancel}
	// Keep Wait blocked while the accept loop can register new workers.
	l.wg.Add(1)
	go l.accept(ctx, handle)
	return l
}

// Addr returns the bound address, including the assigned port.
func (l *Listener) Addr() string { return l.ln.Addr().String() }

// Ready reports whether the listener is still accepting connections.
func (l *Listener) Ready() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.stopped
}

func (l *Listener) accept(ctx context.Context, handle Handler) {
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
			// A failed deadline or a bad exchange affects only this stream.
			_ = run(call, c, func(rw io.ReadWriter) error {
				handle(call, rw)
				return nil
			})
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
