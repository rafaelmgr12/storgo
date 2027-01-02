package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/store"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func TestSourceOptions(t *testing.T) {
	root := t.TempDir()
	local, err := identity.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	valid := strings.Repeat("a", 64)
	for _, tc := range []Options{
		{PullID: valid}, {PullFrom: "127.0.0.1:1"}, {PullFrom: ":42", PullID: valid},
		{PullFrom: "a:0", PullID: valid}, {PullFrom: "a:65536", PullID: valid},
		{PullFrom: "a:80", PullID: "invalid"}, {PullFrom: "a:42", PullID: local},
	} {
		if n, err := NewWithOptions(context.Background(), root, "127.0.0.1:0", tc); err == nil {
			n.Close()
			t.Fatal(tc)
		}
	}

	for _, tc := range []struct{ name, reply, first string }{
		{"disabled", `{"type":"error","error":"catalog unavailable"}`, "protocol"},
		{"bad page", `{"type":"catalog_page"}`, "protocol"},
		{"other source", `{"type":"catalog_page","node_id":"other","ids":[],"next_cursor":null}`, "identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := p2p.Listen("127.0.0.1:0", func(context.Context, []byte) ([]byte, error) {
				return []byte(tc.reply), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			_, stats, first := pullOnceWithError(t, t.TempDir(), l.Addr(), valid)
			if stats.Outcome != "unavailable" || stats.Pages != 0 || stats.Received != 0 || first != tc.first {
				t.Fatalf("cycle=%+v first=%q", stats, first)
			}
		})
	}
}

func TestPullCancellationInterruptsSocket(t *testing.T) {
	for _, block := range []string{"page", "object"} {
		t.Run(block, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			id := strings.Repeat("a", 64)
			peer := strings.Repeat("b", 64)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n, err := NewWithOptions(ctx, t.TempDir(), "127.0.0.1:0", Options{PullFrom: ln.Addr().String(), PullID: peer, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			accept := func() net.Conn {
				if err := ln.(*net.TCPListener).SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
					t.Fatal(err)
				}
				c, err := ln.Accept()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { c.Close() })
				c.SetDeadline(time.Now().Add(4 * time.Second))
				if _, err := readMessage(c); err != nil {
					t.Fatal(err)
				}
				return c
			}
			c := accept()
			if block == "object" {
				msg := fmt.Sprintf(`{"type":"catalog_page","node_id":"%s","ids":["%s"],"next_cursor":null}`, peer, id)
				if err := p2p.WriteFrame(c, []byte(msg)); err != nil {
					t.Fatal(err)
				}
				c.Close()
				c = accept()
				if err := writeMessage(c, message{Type: "object", ID: id, Size: 42, NodeID: peer}); err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(c, "partial"); err != nil {
					t.Fatal(err)
				}
				cancel()
			} else {
				go n.Close()
			}
			select {
			case <-n.pullDone:
			case <-time.After(2 * time.Second):
				t.Fatal("blocked pull")
			}
			if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal(err)
			}
			if err := n.store.Verify(id); !errors.Is(err, store.ErrObjectNotFound) {
				t.Fatal(err)
			}
		})
	}
}

// The channel lets tests wait for actual cycle completion without polling logs.
type cycleLog chan []byte

func (l cycleLog) Write(b []byte) (int, error) {
	select {
	case l <- append([]byte(nil), b...):
	default:
	}
	return len(b), nil
}

type cycleStats struct {
	Outcome                                      string
	Pages, Advertised, Present, Received, Failed int
}

func pullOnce(t testing.TB, root, addr, id string) (*Node, cycleStats) {
	t.Helper()
	n, stats, _ := pullOnceWithError(t, root, addr, id)
	return n, stats
}

func pullOnceWithError(t testing.TB, root, addr, id string) (*Node, cycleStats, string) {
	t.Helper()
	log := make(cycleLog, 2)
	n, err := NewWithOptions(context.Background(), root, "127.0.0.1:0", Options{PullFrom: addr, PullID: id, Logger: slog.New(slog.NewJSONHandler(log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		cycleStats
		First string `json:"first_error"`
	}
	select {
	case raw := <-log:
		if err := json.Unmarshal(raw, &s); err != nil {
			n.Close()
			t.Fatal(err)
		}
	case <-time.After(25 * time.Second):
		n.Close()
		t.Fatal("pull timed out")
	}
	if err := n.Ready(); err != nil {
		n.Close()
		t.Fatal(err)
	}
	if n.ReplicationStats() != (ReplicationStats{}) {
		n.Close()
		t.Fatal("push counters changed")
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	return n, s.cycleStats, s.First
}

func TestPullAfterOutage(t *testing.T) {
	aRoot, bRoot := t.TempDir(), t.TempDir()
	addr := "127.0.0.1:0"
	openA := func() *Node {
		n, err := NewWithOptions(context.Background(), aRoot, addr, Options{PublishCatalog: true})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	a := openA()
	addr = a.Addr()
	b, initial := pullOnce(t, bRoot, addr, a.ID)
	if initial != (cycleStats{"complete", 1, 0, 0, 0, 0}) {
		t.Fatal(initial)
	}
	sentinel, err := b.store.Put(strings.NewReader("private B"))
	if err != nil {
		t.Fatal(err)
	}
	private, err := a.Put(strings.NewReader("private A"))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 10; i++ {
		ids = append(ids, selectObject(t, a, fmt.Sprint(i)))
	}
	id := a.ID
	a.Close()
	if _, s := pullOnce(t, bRoot, a.Addr(), id); s.Outcome != "unavailable" {
		t.Fatal(s)
	}
	a = openA()
	defer a.Close()
	if a.ID != id {
		t.Fatal("source identity changed")
	}
	b, s := pullOnce(t, bRoot, a.Addr(), id)
	if s != (cycleStats{"complete", 1, 10, 0, 10, 0}) {
		t.Fatal(s)
	}
	for _, key := range append(ids, sentinel) {
		if err := b.store.Verify(key); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.store.Verify(private); !errors.Is(err, store.ErrObjectNotFound) {
		t.Fatal(err)
	}
	o := &pullObserver{}
	if _, s := pullOnce(t, bRoot, o.listen(t, a), id); s != (cycleStats{"complete", 1, 10, 10, 0, 0}) || o.pages.Load() != 1 || o.gets.Load() != 0 {
		t.Fatal(s, o.pages.Load(), o.gets.Load())
	}
}
