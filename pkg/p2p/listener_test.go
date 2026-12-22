package p2p_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

const loopback = "127.0.0.1:0"

func listen(t *testing.T, handle p2p.Handler) *p2p.Listener {
	t.Helper()
	l, err := p2p.Listen(loopback, handle)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}

func TestListenBind(t *testing.T) {
	// An invalid address would produce a network error if binding came first.
	var op *net.OpError
	if l, err := p2p.Listen("missing-port", nil); l != nil || err == nil || errors.As(err, &op) {
		t.Fatalf("expected handler validation before binding, got %v, %v", l, err)
	}
	handle := func(context.Context, []byte) ([]byte, error) { return nil, nil }
	l := listen(t, handle)
	if l.Addr() == loopback {
		t.Fatal("listener did not report the assigned port")
	}
	if other, err := p2p.Listen(l.Addr(), handle); err == nil {
		other.Close()
		t.Fatal("bound an occupied address")
	} else if !errors.As(err, &op) {
		t.Fatalf("lost bind error: %v", err)
	}
}

func TestListenEcho(t *testing.T) {
	l := listen(t, func(_ context.Context, msg []byte) ([]byte, error) {
		if len(msg) == 0 {
			return nil, nil
		}
		return msg, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, msg := range [][]byte{nil, {0, 255, 42}, bytes.Repeat([]byte{42}, p2p.MaxFrameSize)} {
		got, err := p2p.Call(ctx, l.Addr(), msg)
		if err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("echo of %d bytes returned %d bytes, %v", len(msg), len(got), err)
		}
	}
}
