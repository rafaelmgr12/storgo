package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func testNode(t *testing.T) *Node {
	t.Helper()
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := n.Close(); err != nil {
			t.Error(err)
		}
	})
	return n
}

func TestPutResponses(t *testing.T) {
	for _, size := range []int64{-1, maxObjectSize + 1} {
		if err := (transfer{}).receiveObject(nil, message{Size: size}); err == nil {
			t.Fatal("accepted invalid size")
		}
	}
	for _, failure := range []error{io.ErrShortWrite, errors.New("directory sync failed")} {
		var out bytes.Buffer
		s := transferStub{put: func(string, int64, io.Reader) error { return failure }}
		tr := transfer{nodeID: "node", store: s}
		tr.respondToPut(&out, message{Type: "put"})
		m, err := readMessage(&out)
		if err != nil || m.Type != "error" || out.Len() != 0 {
			t.Fatalf("expected only error response: %+v %v", m, err)
		}
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestPeerSizeBoundaries(t *testing.T) {
	a, b, c := testNode(t), testNode(t), testNode(t)
	for _, size := range []int64{0, maxObjectSize} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			h := sha256.New()
			id, err := a.Put(io.TeeReader(io.LimitReader(zeros{}, size), h))
			if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != id {
				t.Fatalf("put %q: %v", id, err)
			}
			if err := a.Replicate(ctx, b.Addr(), id); err != nil {
				t.Fatal(err)
			}
			if err := c.Fetch(ctx, b.Addr(), id); err != nil {
				t.Fatal(err)
			}
			if err := c.store.Verify(id); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Simulate losing the acknowledgement after a real destination has committed.
func TestRetryAfterLostAcknowledgement(t *testing.T) {
	a, b := testNode(t), testNode(t)
	id, err := a.Put(strings.NewReader("retry"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, peer := net.Pipe()
	defer peer.Close()
	deadline, _ := ctx.Deadline()
	client.SetDeadline(deadline)
	peer.SetDeadline(deadline)
	done := make(chan error, 1)
	go func() {
		defer peer.Close()
		m, err := readMessage(peer)
		if err == nil {
			err = b.transfers().receiveObject(peer, m)
		}
		done <- err
	}()
	dial := func(context.Context, string) (net.Conn, error) { return client, nil }
	tr := a.transfers()
	tr.dial = dial
	if err := tr.replicate(ctx, "peer", id); err == nil {
		t.Fatal("missing acknowledgement accepted")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := b.store.Verify(id); err != nil {
		t.Fatal(err)
	}
	if err := a.Replicate(ctx, b.Addr(), id); err != nil {
		t.Fatal(err)
	}
	if err := b.store.Verify(id); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRejectsUnexpectedHeader(t *testing.T) {
	n := testNode(t)
	id := fmt.Sprintf("%x", sha256.Sum256(nil))
	for _, m := range []message{
		{Type: "object", ID: id, Size: -1},
		{Type: "object", ID: id, Size: maxObjectSize + 1},
		{Type: "object", ID: id},
	} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		requested := id
		if m.Size == 0 {
			requested = strings.Repeat("f", 64)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		done := make(chan error, 1)
		go func(reply message) {
			c, err := l.Accept()
			if err == nil {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err = readMessage(c); err == nil {
					err = writeMessage(c, reply)
				}
			}
			done <- err
		}(m)
		if err := n.Fetch(ctx, l.Addr().String(), requested); err == nil {
			t.Fatal("unexpected header accepted")
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		cancel()
		if _, err := n.Get(id); err == nil {
			t.Fatal("unexpected object published")
		}
	}
}
