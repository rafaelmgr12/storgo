package node

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Use the public frame codec and literal JSON independently of node.message.
func TestV1HelloWithoutSenderID(t *testing.T) {
	n := testNode(t)
	addr := n.Addr()
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" || port == "0" {
		t.Fatalf("expected bound loopback address, got %q", addr)
	}
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := p2p.WriteFrame(c, []byte(`{"type":"hello"}`)); err != nil {
		t.Fatal(err)
	}
	checkHelloFrame(t, c, "ok", n.ID)
	var extra [1]byte
	if n, err := c.Read(extra[:]); n != 0 || err != io.EOF {
		t.Fatalf("expected EOF after one response, got %d bytes and %v", n, err)
	}
}

func checkHelloFrame(t *testing.T, r io.Reader, kind, id string) {
	t.Helper()
	payload, err := p2p.ReadFrame(r)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["type"] != kind || fields["node_id"] != id {
		t.Fatalf("expected %q from %q, got %s", kind, id, payload)
	}
}

func TestPeerIDV1(t *testing.T) {
	n := testNode(t)
	for _, tc := range []struct {
		name, reply, want string
	}{
		{"ok", `{"type":"ok","node_id":"remote"}`, "remote"},
		{"missing ID", `{"type":"ok"}`, ""},
		{"wrong type", `{"type":"object","node_id":"remote"}`, ""},
		{"malformed", `{`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			deadline := time.Now().Add(5 * time.Second)
			if err := l.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithDeadline(context.Background(), deadline)
			defer cancel()
			type result struct {
				id  string
				err error
			}
			done := make(chan result, 1)
			go func() {
				id, err := n.PeerID(ctx, l.Addr().String())
				done <- result{id, err}
			}()

			c, err := l.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := c.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			checkHelloFrame(t, c, "hello", n.ID)
			if err := p2p.WriteFrame(c, []byte(tc.reply)); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-done:
				if ctx.Err() != nil {
					t.Fatal(ctx.Err())
				}
				if tc.want == "" {
					if got.err == nil || got.id != "" {
						t.Fatalf("accepted invalid reply %s: %q, %v", tc.reply, got.id, got.err)
					}
					return
				}
				if got.err != nil || got.id != tc.want {
					t.Fatalf("PeerID = %q, %v, want %q", got.id, got.err, tc.want)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}

func BenchmarkPeerID(b *testing.B) {
	src, dst := testNode(b), testNode(b)
	addr := dst.Addr()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, err := src.PeerID(ctx, addr)
		if err != nil || id != dst.ID {
			b.Fatalf("PeerID = %q, %v", id, err)
		}
	}
}
