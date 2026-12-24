package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Test peers use the public frame format independently of the private codec.
type message struct {
	Type   string `json:"type"`
	NodeID string `json:"node_id,omitempty"`
	ID     string `json:"id,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

func writeMessage(w io.Writer, m message) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return p2p.WriteFrame(w, raw)
}

func readMessage(r io.Reader) (message, error) {
	raw, err := p2p.ReadFrame(r)
	if err != nil {
		return message{}, err
	}
	var m message
	if err := json.Unmarshal(raw, &m); err != nil {
		return message{}, err
	}
	if m.Type == "" {
		return message{}, errors.New("missing message type")
	}
	return m, nil
}

type testStream struct {
	io.Reader
	io.Writer
}

// Replay the original frame so the production dispatcher sees the exact wire bytes.
func inspectRequest(rw io.ReadWriter) (message, io.ReadWriter, error) {
	var frame bytes.Buffer
	req, err := readMessage(io.TeeReader(rw, &frame))
	return req, testStream{io.MultiReader(&frame, rw), rw}, err
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestPeerSizeBoundaries(t *testing.T) {
	a, b, c := testNode(t), testNode(t), testNode(t)
	for _, size := range []int64{0, peer.MaxObjectSize} {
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
	listener, err := peerconn.Listen("127.0.0.1:0", func(ctx context.Context, rw io.ReadWriter) {
		b.transfers().Serve(ctx, testStream{rw, io.Discard})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := a.Replicate(ctx, listener.Addr(), id); err == nil {
		t.Fatal("missing acknowledgement accepted")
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
		{Type: "object", ID: id, Size: peer.MaxObjectSize + 1},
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

func TestFetchRejectsTruncatedObject(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := l.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("complete"))
	id := hex.EncodeToString(sum[:])
	done := make(chan error, 1)
	send := func(payload string) {
		c, err := l.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		if err := c.SetDeadline(deadline); err != nil {
			done <- err
			return
		}
		if _, err := readMessage(c); err != nil {
			done <- err
			return
		}
		if err := writeMessage(c, message{Type: "object", ID: id, Size: 8}); err != nil {
			done <- err
			return
		}
		_, err = io.WriteString(c, payload)
		done <- err
	}
	go send("short")
	if err := n.Fetch(ctx, l.Addr().String(), id); err == nil {
		t.Fatal("truncated object accepted")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	short := sha256.Sum256([]byte("short"))
	for _, key := range []string{id, hex.EncodeToString(short[:])} {
		if _, err := n.Get(key); !errors.Is(err, store.ErrObjectNotFound) {
			t.Fatalf("partial %s: %v", key, err)
		}
	}
	go send("complete")
	if err := n.Fetch(ctx, l.Addr().String(), id); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := n.store.Verify(id); err != nil {
		t.Fatal(err)
	}
}

func TestNodeRejectsWrongHash(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	c, err := net.DialTimeout("tcp", n.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := writeMessage(c, message{Type: "put", ID: strings.Repeat("a", 64), Size: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, "bad"); err != nil {
		t.Fatal(err)
	}
	m, err := readMessage(c)
	if err != nil || m.Type != "error" {
		t.Fatalf("response %+v, %v", m, err)
	}
	actual := sha256.Sum256([]byte("bad"))
	for _, key := range []string{strings.Repeat("a", 64), hex.EncodeToString(actual[:])} {
		if _, err := n.Get(key); !errors.Is(err, store.ErrObjectNotFound) {
			t.Fatalf("wrong hash %s: %v", key, err)
		}
	}
}

func TestReplicationRequiresMatchingAck(t *testing.T) {
	n, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	id, err := n.Put(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err == nil {
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			var m message
			m, err = readMessage(c)
			if err == nil && (m.Type != "put" || m.Size != 0 || m.ID != id) {
				err = errors.New("unexpected empty object header")
			}
			if err == nil {
				err = writeMessage(c, message{Type: "ok", ID: strings.Repeat("0", 64)})
			}
		}
		done <- err
	}()
	if err := n.Replicate(ctx, l.Addr().String(), id); err == nil {
		t.Fatal("accepted wrong ID")
	}
	if got := n.ReplicationStats(); got != (ReplicationStats{Failures: 1}) {
		t.Fatalf("wrong acknowledgement counted as %+v", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
