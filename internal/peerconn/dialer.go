package peerconn

import (
	"context"
	"crypto/tls"
	"net"
)

// DialTLS returns a function that connects only to the node whose key has the
// given fingerprint. Any other node gets no data and causes ErrPeerKey.
func DialTLS(c *Credentials, fingerprint string) DialFunc {
	config := c.config(func(got string) error {
		if got != fingerprint {
			return ErrPeerKey
		}
		return nil
	})
	return func(ctx context.Context, addr string) (net.Conn, error) {
		raw, err := DialTCP(ctx, addr)
		if err != nil {
			return nil, err
		}
		conn := tls.Client(raw, config)
		if err := handshake(ctx, conn); err != nil {
			return nil, err
		}
		return conn, nil
	}
}

// handshake closes conn if it fails or exceeds its limit.
func handshake(ctx context.Context, conn *tls.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = conn.NetConn().Close()
		return err
	}
	return nil
}
