package node

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// transferStore owns integrity and publication. The peer protocol owns framing,
// size limits and the lifetime of each successful open.
type transferStore interface {
	OpenVerified(id string) (body io.ReadCloser, size int64, err error)
	PutVerified(id string, size int64, src io.Reader) error
}

const maxObjectSize int64 = 64 << 20

// transfer handles one peer operation using a borrowed stream.
type transfer struct {
	catalog *catalog.Catalog
	nodeID  string
	store   transferStore
	dial    peerconn.DialFunc
}

func (t transfer) serve(ctx context.Context, c io.ReadWriter) {
	raw, err := p2p.ReadFrame(c)
	if err != nil {
		return
	}
	m, err := decodeMessage(raw)
	if err != nil {
		return
	}
	switch m.Type {
	case "catalog":
		t.serveCatalog(ctx, c, raw)
	case "hello":
		_ = writeMessage(c, message{Type: "ok", NodeID: t.nodeID})
	case "put":
		t.respondToPut(c, m)
	case "get":
		_ = t.sendObject(c, m.ID)
	default:
		_ = writeMessage(c, message{Type: "error", Error: "unknown request"})
	}
}

func validTransferSize(size int64) bool {
	return size >= 0 && size <= maxObjectSize
}

func (t transfer) open(id string) (io.ReadCloser, int64, error) {
	r, size, err := t.store.OpenVerified(id)
	if err != nil {
		return nil, 0, err
	}
	if !validTransferSize(size) {
		r.Close()
		return nil, 0, errors.New("invalid object size")
	}
	return r, size, nil
}

func (t transfer) sendObject(w io.Writer, id string) error {
	r, size, err := t.open(id)
	if err != nil {
		_ = writeMessage(w, message{Type: "error", Error: err.Error()})
		return err
	}
	defer r.Close()
	// Once a header starts, any further frame would be read as payload.
	if err := writeMessage(w, message{Type: "object", ID: id, Size: size, NodeID: t.nodeID}); err != nil {
		return err
	}
	_, err = io.CopyN(w, r, size)
	return err
}

func (t transfer) replicate(ctx context.Context, addr, id string) error {
	r, size, err := t.open(id)
	if err != nil {
		return err
	}
	defer r.Close()
	return peerconn.Transfer(ctx, addr, t.dial, func(c io.ReadWriter) error {
		if err := writeMessage(c, message{Type: "put", NodeID: t.nodeID, ID: id, Size: size}); err != nil {
			return err
		}
		if _, err := io.CopyN(c, r, size); err != nil {
			return err
		}
		m, err := readMessage(c)
		if err != nil {
			return err
		}
		if m.Type != "ok" || m.ID != id {
			return fmt.Errorf("replication rejected: %s", m.Error)
		}
		return nil
	})
}

func (t transfer) receiveObject(r io.Reader, m message) error {
	if !validTransferSize(m.Size) {
		return errors.New("invalid object size")
	}
	return t.store.PutVerified(m.ID, m.Size, r)
}

func (t transfer) respondToPut(c io.ReadWriter, m message) {
	if err := t.receiveObject(c, m); err != nil {
		_ = writeMessage(c, message{Type: "error", Error: err.Error()})
		return
	}
	// An acknowledgement failure cannot safely undo a completed publication.
	_ = writeMessage(c, message{Type: "ok", NodeID: t.nodeID, ID: m.ID})
}

func (t transfer) fetch(ctx context.Context, addr, id string) error {
	return t.fetchFrom(ctx, addr, id, "")
}

// Automatic downloads pin the expected source on each separate connection.
// The historical manual fetch contract only requires a matching object ID.
func (t transfer) fetchFrom(ctx context.Context, addr, id, expected string) error {
	return peerconn.Transfer(ctx, addr, t.dial, func(c io.ReadWriter) error {
		if err := writeMessage(c, message{Type: "get", NodeID: t.nodeID, ID: id}); err != nil {
			return err
		}
		m, err := readMessage(c)
		if err != nil {
			return err
		}
		if m.Type == "object" && expected != "" && m.NodeID != expected {
			return errSourceChanged
		}
		if m.Type != "object" || m.ID != id {
			return fmt.Errorf("fetch rejected: %s", m.Error)
		}
		return t.receiveObject(c, m)
	})
}
