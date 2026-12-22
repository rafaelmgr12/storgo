package p2p

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rafaelmgr12/storgo/internal/peerconn"
)

// Call sends one v1 message to the TCP address addr and returns the first
// complete reply. Each call opens a new connection and closes it on return.
// Dialing, writing and reading share 30 seconds or the earlier deadline of
// ctx. Canceling ctx interrupts the exchange. Call never retries.
//
// Both messages may contain zero to [MaxFrameSize] bytes. A nil msg is empty.
// Leave msg unchanged until Call returns. The caller owns the reply.
// On failure the reply is nil, even if the peer processed the request.
//
// This experimental protocol provides no authentication or encryption.
// Use it only on trusted networks.
func Call(ctx context.Context, addr string, msg []byte) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("p2p: nil context")
	}
	if len(msg) > MaxFrameSize {
		return nil, ErrFrameTooLarge
	}

	var reply []byte
	err := peerconn.Exchange(ctx, addr, peerconn.DialTCP, func(rw io.ReadWriter) error {
		if err := WriteFrame(rw, msg); err != nil {
			return err
		}
		var err error
		reply, err = ReadFrame(rw)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("p2p call %s: %w", addr, err)
	}
	return reply, nil
}
