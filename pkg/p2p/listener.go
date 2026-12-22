package p2p

import (
	"context"
	"errors"
	"io"

	"github.com/rafaelmgr12/storgo/internal/peerconn"
)

// Handler processes one request and returns one reply. Calls may run
// concurrently. Each invocation owns its request and may return it as the
// reply. Do not modify the reply after returning. A nil reply is empty.
//
// An error or a reply larger than [MaxFrameSize] closes the connection
// without sending any bytes. Encode application rejections in a normal
// reply if the caller needs to understand them.
//
// Honor context cancellation on timeout or listener shutdown. Never call
// the listener's Close or Wait from its handler. Both wait for it to return.
type Handler func(context.Context, []byte) ([]byte, error)

// Listener serves one v1 request per TCP connection. Its methods are safe
// for concurrent use.
type Listener struct {
	tcp *peerconn.Listener
}

// Listen binds addr and starts serving calls with a non-nil handler.
// It returns bind errors synchronously. Each of up to 32 concurrent
// connections has 30 seconds from acceptance to read, handle and reply.
// Excess connections close immediately. Call [Listener.Close] when done.
//
// This experimental protocol provides no authentication or encryption.
// Use it only on trusted networks.
func Listen(addr string, handle Handler) (*Listener, error) {
	if handle == nil {
		return nil, errors.New("p2p: nil handler")
	}
	tcp, err := peerconn.Listen(addr, func(ctx context.Context, rw io.ReadWriter) {
		msg, err := ReadFrame(rw)
		if err != nil || ctx.Err() != nil {
			return
		}
		reply, err := handle(ctx, msg)
		if err != nil || ctx.Err() != nil {
			return
		}
		// WriteFrame checks the size before writing even the header.
		// Returning closes this connection on both success and failure.
		_ = WriteFrame(rw, reply)
	})
	if err != nil {
		return nil, err
	}
	return &Listener{tcp: tcp}, nil
}

// Addr returns the bound TCP address, including the port chosen for :0.
func (l *Listener) Addr() string { return l.tcp.Addr() }

// Close stops admission, cancels active handlers and waits for them to exit.
// Repeated calls return the same result as [Listener.Wait].
func (l *Listener) Close() error { return l.tcp.Close() }

// Wait waits for shutdown without initiating it. It returns the terminal
// accept error or nil if Close initiated shutdown. Individual request
// failures do not stop the listener.
func (l *Listener) Wait() error { return l.tcp.Wait() }
