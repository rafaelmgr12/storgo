package p2p_test

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func TestListenFailureIsolation(t *testing.T) {
	var calls atomic.Int32
	l := listen(t, func(_ context.Context, msg []byte) ([]byte, error) {
		calls.Add(1)
		switch string(msg) {
		case "E":
			return []byte("discard me"), errors.New("private detail")
		case "L":
			return make([]byte, p2p.MaxFrameSize+1), nil
		default:
			return msg, nil
		}
	})

	for _, tc := range []struct {
		name      string
		wire      []byte
		wantCalls int32
	}{
		{"wrong version", []byte{2, 0, 0, 0, 0}, 0},
		{"oversized request", []byte{1, 0, 16, 0, 1}, 0},
		{"short body", []byte{1, 0, 0, 0, 2, 'E'}, 0},
		{"handler error", []byte{1, 0, 0, 0, 1, 'E'}, 1},
		{"oversized reply", []byte{1, 0, 0, 0, 1, 'L'}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			c, err := net.DialTimeout("tcp", l.Addr(), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Write(tc.wire); err != nil {
				t.Fatal(err)
			}
			if err := c.(*net.TCPConn).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			// Inspect the wire directly. A framing error at the caller
			// could otherwise hide leaked error text or a partial reply.
			if n, err := c.Read(make([]byte, 1)); n != 0 || err != io.EOF {
				t.Fatalf("expected silent close, read %d bytes, %v", n, err)
			}
			if got := calls.Load() - before; got != tc.wantCalls {
				t.Fatalf("handler ran %d times, want %d", got, tc.wantCalls)
			}
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if reply, err := p2p.Call(ctx, l.Addr(), []byte("ok")); err != nil || string(reply) != "ok" {
		t.Fatalf("next call returned %q, %v", reply, err)
	}
}

func TestListenConcurrentShutdown(t *testing.T) {
	started := make(chan context.Context, 1)
	l := listen(t, func(ctx context.Context, msg []byte) ([]byte, error) {
		if string(msg) == "hold" {
			started <- ctx
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return msg, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	waited := make(chan error, 1)
	go func() { waited <- l.Wait() }()
	held := make(chan error, 1)
	go func() {
		_, err := p2p.Call(ctx, l.Addr(), []byte("hold"))
		held <- err
	}()

	var handlerCtx context.Context
	select {
	case handlerCtx = <-started:
	case <-ctx.Done():
		t.Fatal("first handler did not start")
	}
	if reply, err := p2p.Call(ctx, l.Addr(), []byte("fast")); err != nil || string(reply) != "fast" {
		t.Fatalf("independent call returned %q, %v", reply, err)
	}
	if err := handlerCtx.Err(); err != nil {
		t.Fatalf("first handler canceled early: %v", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- l.Close() }()
	await := func(name string, done <-chan error, want error) {
		t.Helper()
		select {
		case err := <-done:
			if !errors.Is(err, want) {
				t.Fatalf("%s: got %v, want %v", name, err, want)
			}
		case <-ctx.Done():
			t.Fatalf("%s did not return", name)
		}
	}
	await("Close", closed, nil)
	await("Wait", waited, nil)
	await("Call", held, io.EOF)
	if handlerCtx.Err() != context.Canceled {
		t.Fatalf("handler context: %v, want canceled", handlerCtx.Err())
	}
}
