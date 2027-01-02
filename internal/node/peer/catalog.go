package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

var (
	ErrBadPage       = errors.New("invalid catalog response")
	ErrSourceChanged = errors.New("unexpected source identity")
)

// Reject ambiguous fields of one object (including duplicate or differently
// cased JSON keys) and more than limit of them. Callers check nested objects.
func fields(raw []byte, limit int) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil, ErrBadPage
	}
	obj := make(map[string]json.RawMessage)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || obj[name] != nil || len(obj) >= limit {
			return nil, ErrBadPage
		}
		var val json.RawMessage
		if err = d.Decode(&val); err != nil {
			return nil, ErrBadPage
		}
		obj[name] = val
	}
	if _, err = d.Token(); err != nil {
		return nil, ErrBadPage
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrBadPage
	}
	return obj, nil
}

func (t Peer) serveCatalog(ctx context.Context, c io.Writer, raw []byte) {
	fail := func(reason string) { _ = writeMessage(c, message{Type: "error", Error: reason}) }
	if t.catalog == nil {
		fail("catalog unavailable")
		return
	}
	m, err := fields(raw, 4)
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

// ListPage validates the entire response against the expected source and cursor.
func ListPage(ctx context.Context, addr, expected, after string) (catalog.Page, error) {
	req, err := json.Marshal(struct {
		Type  string `json:"type"`
		After string `json:"after,omitempty"`
	}{"catalog", after})
	if err != nil {
		return catalog.Page{}, err
	}
	raw, err := call(ctx, addr, peerconn.DialTCP, req)
	if err != nil {
		return catalog.Page{}, err
	}
	return decodePage(raw, expected, after)
}

func decodePage(raw []byte, expected, after string) (catalog.Page, error) {
	m, err := fields(raw, 4)
	var kind, id string
	if err != nil || json.Unmarshal(m["type"], &kind) != nil {
		return catalog.Page{}, ErrBadPage
	}
	if kind == "error" {
		return catalog.Page{}, catalog.ErrUnavailable
	}
	if kind != "catalog_page" || len(m) != 4 {
		return catalog.Page{}, ErrBadPage
	}
	if json.Unmarshal(m["node_id"], &id) != nil || id != expected {
		return catalog.Page{}, ErrSourceChanged
	}
	var p catalog.Page
	if json.Unmarshal(m["ids"], &p.IDs) != nil || p.IDs == nil || len(p.IDs) > catalog.PageSize {
		return catalog.Page{}, ErrBadPage
	}
	prev := after
	for _, key := range p.IDs {
		if !store.ValidObjectID(key) || key <= prev {
			return catalog.Page{}, ErrBadPage
		}
		prev = key
	}
	if string(m["next_cursor"]) != "null" {
		if len(p.IDs) != catalog.PageSize || json.Unmarshal(m["next_cursor"], &p.Next) != nil || p.Next != prev {
			return catalog.Page{}, ErrBadPage
		}
	}
	return p, nil
}
