package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/replication"
	"github.com/rafaelmgr12/storgo/internal/store"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// A publisher drains local HTTP selection changes before closing SQLite.
// The peer listener separately drains all in-flight catalog reads.
type publisher struct {
	db      *catalog.Catalog
	mu      sync.Mutex
	closing bool
	active  sync.WaitGroup
}

func (p *publisher) close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.closing = true
	p.mu.Unlock()
	p.active.Wait()
	return p.db.Close()
}

func (n *Node) Publishing() bool { return n.publisher != nil }

// SetShared changes catalog membership, never object contents.
func (n *Node) SetShared(ctx context.Context, id string, shared bool) error {
	p := n.publisher
	if p == nil {
		return catalog.ErrUnavailable
	}
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return catalog.ErrUnavailable
	}
	p.active.Add(1)
	p.mu.Unlock()
	defer p.active.Done()
	return p.db.Set(ctx, id, shared)
}

var (
	errBadPage       = replication.ErrProtocol
	errSourceChanged = replication.ErrIdentity
)

// Reject ambiguous top-level fields (including duplicate or differently
// cased JSON keys). Catalog fields contain only strings, null or string lists.
func fields(raw []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errBadPage
	}
	obj := make(map[string]json.RawMessage)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || obj[name] != nil || len(obj) >= 4 {
			return nil, errBadPage
		}
		var val json.RawMessage
		if err = d.Decode(&val); err != nil {
			return nil, errBadPage
		}
		obj[name] = val
	}
	if _, err = d.Token(); err != nil {
		return nil, errBadPage
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errBadPage
	}
	return obj, nil
}

func (t transfer) serveCatalog(ctx context.Context, c io.Writer, raw []byte) {
	fail := func(reason string) { _ = writeMessage(c, message{Type: "error", Error: reason}) }
	if t.catalog == nil {
		fail("catalog unavailable")
		return
	}
	m, err := fields(raw)
	var after, kind string
	if err != nil || json.Unmarshal(m["type"], &kind) != nil || kind != "catalog" || len(m) > 2 ||
		(len(m) == 2 && (json.Unmarshal(m["after"], &after) != nil || !store.ValidObjectID(after))) {
		fail("invalid cursor")
		return
	}
	p, err := t.catalog.List(ctx, after)
	if err != nil {
		fail("catalog unavailable")
		return
	}
	var next *string
	if p.Next != "" {
		next = &p.Next
	}
	reply, err := json.Marshal(struct {
		Type   string   `json:"type"`
		NodeID string   `json:"node_id"`
		IDs    []string `json:"ids"`
		Next   *string  `json:"next_cursor"`
	}{"catalog_page", t.nodeID, p.IDs, next})
	if err == nil {
		_ = p2p.WriteFrame(c, reply)
	}
}

func listPage(ctx context.Context, addr, expected, after string) (catalog.Page, error) {
	req, err := json.Marshal(struct {
		Type  string `json:"type"`
		After string `json:"after,omitempty"`
	}{"catalog", after})
	if err != nil {
		return catalog.Page{}, err
	}
	raw, err := p2p.Call(ctx, addr, req)
	if err != nil {
		return catalog.Page{}, err
	}
	return decodePage(raw, expected, after)
}

func decodePage(raw []byte, expected, after string) (catalog.Page, error) {
	m, err := fields(raw)
	var kind, id string
	if err != nil || json.Unmarshal(m["type"], &kind) != nil {
		return catalog.Page{}, errBadPage
	}
	if kind == "error" {
		return catalog.Page{}, catalog.ErrUnavailable
	}
	if kind != "catalog_page" || len(m) != 4 {
		return catalog.Page{}, errBadPage
	}
	if json.Unmarshal(m["node_id"], &id) != nil || id != expected {
		return catalog.Page{}, errSourceChanged
	}
	var p catalog.Page
	if json.Unmarshal(m["ids"], &p.IDs) != nil || p.IDs == nil || len(p.IDs) > catalog.PageSize {
		return catalog.Page{}, errBadPage
	}
	prev := after
	for _, key := range p.IDs {
		if !store.ValidObjectID(key) || key <= prev {
			return catalog.Page{}, errBadPage
		}
		prev = key
	}
	if string(m["next_cursor"]) != "null" {
		if len(p.IDs) != catalog.PageSize || json.Unmarshal(m["next_cursor"], &p.Next) != nil || p.Next != prev {
			return catalog.Page{}, errBadPage
		}
	}
	return p, nil
}
