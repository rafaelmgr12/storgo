package peerconn

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/identity"
)

// newPeer returns credentials whose certificate has already expired.
func newPeer(t *testing.T) (*Credentials, string) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := newCredentials(key, time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := identity.Fingerprint(public)
	if err != nil {
		t.Fatal(err)
	}
	return c, fingerprint
}

func listenTLS(t *testing.T, c *Credentials, handle KeyHandler) *Listener {
	t.Helper()
	l, err := ListenTLS("127.0.0.1:0", c, handle)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestTLSExchange(t *testing.T) {
	server, serverKey := newPeer(t)
	client, clientKey := newPeer(t)
	got := make(chan string, 1)
	l := listenTLS(t, server, func(_ context.Context, key string, rw io.ReadWriter) {
		got <- key
		_, _ = io.CopyN(rw, rw, 1<<20)
	})
	sent := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	received := make([]byte, len(sent))
	err := Exchange(t.Context(), l.Addr(), DialTLS(client, serverKey), func(rw io.ReadWriter) error {
		var wg sync.WaitGroup
		var writeErr error
		wg.Go(func() { _, writeErr = rw.Write(sent) })
		_, err := io.ReadFull(rw, received)
		wg.Wait()
		return errors.Join(err, writeErr)
	})
	if err != nil || !bytes.Equal(received, sent) {
		t.Errorf("exchange = %v, same bytes %v", err, bytes.Equal(received, sent))
	}
	if key := <-got; key != clientKey {
		t.Errorf("handler got key %s, want %s", key, clientKey)
	}
}

func TestTLSRefusals(t *testing.T) {
	server, serverKey := newPeer(t)
	client, clientKey := newPeer(t)
	var served atomic.Int32
	l := listenTLS(t, server, func(context.Context, string, io.ReadWriter) { served.Add(1) })
	plain := func(change func(*tls.Config)) DialFunc {
		config := client.config(func(string) error { return nil })
		change(config)
		return func(ctx context.Context, addr string) (net.Conn, error) {
			c, err := DialTCP(ctx, addr)
			if err != nil {
				return nil, err
			}
			return tls.Client(c, config), nil
		}
	}
	for name, dial := range map[string]DialFunc{
		"wrong key":      DialTLS(client, clientKey),
		"no certificate": plain(func(c *tls.Config) { c.Certificates = nil }),
		"TLS 1.2":        plain(func(c *tls.Config) { c.MinVersion, c.MaxVersion = tls.VersionTLS12, tls.VersionTLS12 }),
		"no protocol":    plain(func(c *tls.Config) { c.NextProtos, c.VerifyConnection = nil, nil }),
		"plain TCP":      DialTCP,
	} {
		err := Exchange(t.Context(), l.Addr(), dial, func(rw io.ReadWriter) error {
			if _, err := rw.Write([]byte("storgo request")); err != nil {
				return err
			}
			b, err := io.ReadAll(rw)
			if err == nil && name == "plain TCP" && !bytes.Contains(b, []byte("storgo")) {
				return io.EOF // At most a TLS alert.
			}
			return err
		})
		if err == nil {
			t.Errorf("%s: the exchange succeeded", name)
		}
		if errors.Is(err, ErrPeerKey) != (name == "wrong key") {
			t.Errorf("%s: error = %v, ErrPeerKey only for a wrong key", name, err)
		}
	}
	if err := Exchange(t.Context(), l.Addr(), DialTLS(client, serverKey), func(rw io.ReadWriter) error {
		_, err := io.ReadAll(rw)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := served.Load(); n != 1 {
		t.Errorf("the handler ran %d times, want only the valid connection", n)
	}
}
