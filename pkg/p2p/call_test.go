package p2p_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Run the scripted peer on the test goroutine. Keep its write side open
// unless the script explicitly ends the reply, so Call cannot wait for EOF.
func callWithPeer(t *testing.T, ctx context.Context, msg []byte, respond func(*net.TCPConn)) ([]byte, error) {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := ln.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	type result struct {
		reply []byte
		err   error
	}
	done := make(chan result, 1)
	go func() {
		reply, err := p2p.Call(ctx, ln.Addr().String(), msg)
		done <- result{reply, err}
	}()

	c, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	got, err := p2p.ReadFrame(c)
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("request = %d bytes, %v, want %d matching bytes", len(got), err, len(msg))
	}
	respond(c)
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected client close after one request, got %v", err)
	}
	select {
	case res := <-done:
		return res.reply, res.err
	case <-time.After(time.Until(deadline)):
		t.Fatal("Call did not return")
		return nil, nil
	}
}

func TestCall(t *testing.T) {
	max := bytes.Repeat([]byte{0xff}, p2p.MaxFrameSize)
	for _, tc := range []struct {
		name       string
		msg, reply []byte
	}{
		{"binary", []byte{0, 255, 42}, []byte{128, 0, 1}},
		{"nil", nil, []byte("ok")},
		{"empty", []byte{}, []byte{}},
		{"maximum", max, max},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := callWithPeer(t, context.Background(), tc.msg, func(c *net.TCPConn) {
				if err := p2p.WriteFrame(c, tc.reply); err != nil {
					t.Fatal(err)
				}
			})
			if err != nil || !bytes.Equal(got, tc.reply) {
				t.Fatalf("reply = %d bytes, %v, want %d matching bytes", len(got), err, len(tc.reply))
			}
		})
	}
}

func TestCallBeforeDial(t *testing.T) {
	// If Call dials, this address will produce a network error.
	const addr = "missing-port"
	var nilCtx context.Context
	if reply, err := p2p.Call(nilCtx, addr, nil); err == nil || reply != nil {
		t.Fatalf("nil context: reply = %v, err = %v", reply, err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		msg  []byte
		want error
	}{
		{"too large", context.Background(), make([]byte, p2p.MaxFrameSize+1), p2p.ErrFrameTooLarge},
		{"canceled", canceled, nil, context.Canceled},
		{"expired", expired, nil, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply, err := p2p.Call(tc.ctx, addr, tc.msg)
			var op *net.OpError
			if reply != nil || !errors.Is(err, tc.want) || errors.As(err, &op) {
				t.Fatalf("got %v, %v, want nil, %v before dial", reply, err, tc.want)
			}
		})
	}
}

func TestCallInvalidReply(t *testing.T) {
	for _, tc := range []struct {
		name string
		wire []byte
		want error
	}{
		{"version", []byte{2, 0, 0, 0, 0}, p2p.ErrFrameVersion},
		{"too large", []byte{1, 0, 16, 0, 1}, p2p.ErrFrameTooLarge},
		{"missing", nil, io.EOF},
		{"short header", []byte{1, 0}, io.ErrUnexpectedEOF},
		{"missing body", []byte{1, 0, 0, 0, 2}, io.EOF},
		{"short body", []byte{1, 0, 0, 0, 2, 42}, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply, err := callWithPeer(t, context.Background(), nil, func(c *net.TCPConn) {
				if _, err := c.Write(tc.wire); err != nil {
					t.Fatal(err)
				}
				// Invalid headers must fail even if the peer stays open.
				if tc.want == io.EOF || tc.want == io.ErrUnexpectedEOF {
					if err := c.CloseWrite(); err != nil {
						t.Fatal(err)
					}
				}
			})
			if reply != nil || !errors.Is(err, tc.want) {
				t.Fatalf("got %v, %v, want nil, %v", reply, err, tc.want)
			}
		})
	}
}

func TestCallCancelDuringReply(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reply, err := callWithPeer(t, ctx, nil, func(c *net.TCPConn) {
		// The request has arrived. Withhold the reply until Call closes.
		cancel()
	})
	if reply != nil || !errors.Is(err, context.Canceled) || !errors.Is(err, net.ErrClosed) {
		t.Fatalf("expected nil reply and both cancellation and socket errors, got %v, %v", reply, err)
	}
}

func TestCallEarlierDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reply, err := callWithPeer(t, ctx, nil, func(*net.TCPConn) {})
	if reply != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected nil reply and caller deadline, got %v, %v", reply, err)
	}
}
