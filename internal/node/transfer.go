package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/rafaelmgr12/storgo/internal/store"
)

// transferStore owns integrity and publication. The peer protocol owns framing,
// size limits and the lifetime of each successful open.
type transferStore interface {
	OpenVerified(id string) (body io.ReadCloser, size int64, err error)
	PutVerified(id string, size int64, src io.Reader) error
}

var _ transferStore = (*store.ObjectStore)(nil)

type dialPeer func(context.Context, string) (net.Conn, error)

func openTransfer(s transferStore, id string) (io.ReadCloser, int64, error) {
	r, size, err := s.OpenVerified(id)
	if err != nil {
		return nil, 0, err
	}
	if size < 0 || size > maxObjectSize {
		r.Close()
		return nil, 0, errors.New("invalid object size")
	}
	return r, size, nil
}

func sendObject(w io.Writer, s transferStore, nodeID, id string) error {
	r, size, err := openTransfer(s, id)
	if err != nil {
		_ = writeMessage(w, message{Type: "error", Error: err.Error()})
		return err
	}
	defer r.Close()
	// Once a header starts, any further frame would be read as payload.
	if err := writeMessage(w, message{Type: "object", ID: id, Size: size, NodeID: nodeID}); err != nil {
		return err
	}
	_, err = io.CopyN(w, r, size)
	return err
}

func replicate(ctx context.Context, s transferStore, dial dialPeer, addr, nodeID, id string) error {
	r, size, err := openTransfer(s, id)
	if err != nil {
		return err
	}
	defer r.Close()
	c, err := dial(ctx, addr)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := writeMessage(c, message{Type: "put", NodeID: nodeID, ID: id, Size: size}); err != nil {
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
}

func receiveObject(r io.Reader, s transferStore, m message) error {
	if m.Size < 0 || m.Size > maxObjectSize {
		return errors.New("invalid object size")
	}
	return s.PutVerified(m.ID, m.Size, r)
}

func respondToPut(c io.ReadWriter, s transferStore, nodeID string, m message) {
	if err := receiveObject(c, s, m); err != nil {
		_ = writeMessage(c, message{Type: "error", Error: err.Error()})
		return
	}
	// An acknowledgement failure cannot safely undo a completed publication.
	_ = writeMessage(c, message{Type: "ok", NodeID: nodeID, ID: m.ID})
}
