package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

// transferStore owns integrity and publication. The peer protocol owns framing,
// size limits and the lifetime of each successful open.
type transferStore interface {
	OpenVerified(id string) (body io.ReadCloser, size int64, err error)
	PutVerified(id string, size int64, src io.Reader) error
}

const maxObjectSize int64 = 64 << 20

type dialPeer func(context.Context, string) (net.Conn, error)

// transfer handles a single peer operation. It borrows inbound connections
// and owns the connections it dials.
type transfer struct {
	nodeID string
	store  transferStore
	dial   dialPeer
}

func (t transfer) serve(c io.ReadWriter) {
	m, err := readMessage(c)
	if err != nil {
		return
	}
	switch m.Type {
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

func (t transfer) connect(ctx context.Context, addr string) (net.Conn, func(), error) {
	c, err := t.dial(ctx, addr)
	if err != nil {
		return nil, nil, err
	}
	// Cancellation can race with the caller's deferred release.
	closeConn := sync.OnceFunc(func() { _ = c.Close() })
	stop := context.AfterFunc(ctx, closeConn)
	return c, func() {
		stop()
		closeConn()
	}, nil
}

func (t transfer) peerID(ctx context.Context, addr string) (string, error) {
	c, release, err := t.connect(ctx, addr)
	if err != nil {
		return "", err
	}
	defer release()
	if err := writeMessage(c, message{Type: "hello", NodeID: t.nodeID}); err != nil {
		return "", err
	}
	m, err := readMessage(c)
	if err != nil {
		return "", err
	}
	if m.Type != "ok" || m.NodeID == "" {
		return "", errors.New("invalid hello response")
	}
	return m.NodeID, nil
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
	c, release, err := t.connect(ctx, addr)
	if err != nil {
		return err
	}
	defer release()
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
	c, release, err := t.connect(ctx, addr)
	if err != nil {
		return err
	}
	defer release()
	if err := writeMessage(c, message{Type: "get", NodeID: t.nodeID, ID: id}); err != nil {
		return err
	}
	m, err := readMessage(c)
	if err != nil {
		return err
	}
	if m.Type != "object" || m.ID != id {
		return fmt.Errorf("fetch rejected: %s", m.Error)
	}
	return t.receiveObject(c, m)
}
