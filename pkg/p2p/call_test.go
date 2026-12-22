package p2p_test

import (
	"bytes"
	"context"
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
