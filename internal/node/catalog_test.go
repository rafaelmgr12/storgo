package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

func publishingNode(t testing.TB) *Node {
	t.Helper()
	n, err := NewWithOptions(context.Background(), t.TempDir(), "127.0.0.1:0", Options{PublishCatalog: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return n
}

func selectObject(t testing.TB, n *Node, value string) string {
	t.Helper()
	id, err := n.Put(strings.NewReader(value))
	if err != nil {
		t.Fatal(err)
	}
	if err := n.SetShared(context.Background(), id, true); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCatalogTCP(t *testing.T) {
	ctx := context.Background()
	off := testNode(t)
	if _, err := peer.ListPage(ctx, off.Addr(), off.ID, ""); !errors.Is(err, catalog.ErrUnavailable) {
		t.Fatal(err)
	}
	n := publishingNode(t)
	if _, err := n.Put(strings.NewReader("private")); err != nil {
		t.Fatal(err)
	}
	p, err := peer.ListPage(ctx, n.Addr(), n.ID, "")
	if err != nil || len(p.IDs) != 0 || p.Next != "" {
		t.Fatal(p, err)
	}
	var want []string
	for i := 0; i < 512; i++ {
		want = append(want, selectObject(t, n, fmt.Sprint(i)))
	}
	slices.Sort(want)
	first, err := peer.ListPage(ctx, n.Addr(), n.ID, "")
	if err != nil || !slices.Equal(first.IDs, want[:256]) || first.Next != want[255] {
		t.Fatal("first", err)
	}
	last, err := peer.ListPage(ctx, n.Addr(), n.ID, first.Next)
	if err != nil || !slices.Equal(last.IDs, want[256:]) || last.Next != "" {
		t.Fatal("last", err)
	}
	if _, err = peer.ListPage(ctx, n.Addr(), off.ID, ""); !errors.Is(err, peer.ErrSourceChanged) {
		t.Fatal(err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if err := n.SetShared(ctx, want[0], false); !errors.Is(err, catalog.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCatalogRequest(t *testing.T) {
	n := publishingNode(t)
	for _, req := range []string{`{"type":"catalog","after":null}`, `{"type":"catalog","after":"bad"}`, `{"type":"catalog","after":""}`, `{"type":"catalog","type":"catalog"}`, `{"type":"catalog","After":"bad"}`} {
		b, err := p2p.Call(context.Background(), n.Addr(), []byte(req))
		if err != nil || !bytes.Contains(b, []byte("invalid cursor")) {
			t.Fatal(req, string(b), err)
		}
	}
	c, err := net.DialTimeout("tcp", n.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	var b bytes.Buffer
	if err := p2p.WriteFrame(&b, []byte(`{"type":"catalog"}`)); err != nil {
		t.Fatal(err)
	}
	for _, ch := range b.Bytes() {
		if _, err := c.Write([]byte{ch}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := p2p.ReadFrame(c)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Type   string
		NodeID string `json:"node_id"`
		IDs    []string
		Next   json.RawMessage `json:"next_cursor"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || page.Type != "catalog_page" || page.NodeID != n.ID || page.IDs == nil || len(page.IDs) != 0 || string(page.Next) != "null" {
		t.Fatalf("unexpected empty page %s: %v", raw, err)
	}
}
