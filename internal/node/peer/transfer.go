package peer

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Store owns integrity and publication. The peer protocol owns framing,
// size limits and the lifetime of each successful open.
type Store interface {
	OpenVerified(id string) (body io.ReadCloser, size int64, err error)
	PutVerified(id string, size int64, src io.Reader) error
}

// MaxObjectSize limits the binary body of an object transfer.
const MaxObjectSize int64 = 64 << 20

// ErrFetchRejected means that the peer answered without the requested object.
var ErrFetchRejected = errors.New("fetch rejected")

var (
	// ErrNotPaired means that the peer gives no access to the key of this node.
	ErrNotPaired = errors.New("not paired")
	// ErrNotPublished means that the peer does not offer an object right now.
	ErrNotPublished = errors.New("not published")
)

// CatalogReader lists the selected IDs visible to peers.
type CatalogReader interface {
	List(ctx context.Context, after string) (catalog.Page, error)
}

// Peer handles one peer operation using a borrowed stream.
type Peer struct {
	catalog CatalogReader
	nodeID  string
	store   Store
	dial    peerconn.DialFunc

	folder       FolderSource
	folderDest   string // The only node that may read folder.
	receiptsFrom string // Sender recorded with its receipts.
}

// New binds a node identity and its storage. A nil reader disables publishing.
func New(id string, objects Store, reader CatalogReader) Peer {
	return Peer{nodeID: id, store: objects, catalog: reader, dial: peerconn.DialTCP}
}

// WithDial returns a copy of t that connects to peers with dial.
func (t Peer) WithDial(dial peerconn.DialFunc) Peer {
	t.dial = dial
	return t
}

// Serve handles one request. The caller owns the connection.
func (t Peer) Serve(ctx context.Context, c io.ReadWriter) {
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
	case "folder", "folder_unconfirmed":
		t.serveFolder(ctx, c, raw)
	case "folder_receipt":
		t.serveReceipt(ctx, c, raw)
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
	return size >= 0 && size <= MaxObjectSize
}

func (t Peer) open(id string) (io.ReadCloser, int64, error) {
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

func (t Peer) sendObject(w io.Writer, id string) error {
	r, size, err := t.open(id)
	if err != nil {
		_ = writeMessage(w, message{Type: "error", Error: err.Error()})
		return err
	}
	defer r.Close()
	return t.sendBody(w, id, r, size)
}

func (t Peer) sendBody(w io.Writer, id string, r io.Reader, size int64) error {
	// Once a header starts, any further frame would be read as payload.
	if err := writeMessage(w, message{Type: "object", ID: id, Size: size, NodeID: t.nodeID}); err != nil {
		return err
	}
	_, err := io.CopyN(w, r, size)
	return err
}

// Replicate sends a verified object and waits for a matching acknowledgement.
func (t Peer) Replicate(ctx context.Context, addr, id string) error {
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

func (t Peer) receiveObject(r io.Reader, m message) error {
	if !validTransferSize(m.Size) {
		return errors.New("invalid object size")
	}
	return t.store.PutVerified(m.ID, m.Size, r)
}

func (t Peer) respondToPut(c io.ReadWriter, m message) {
	if err := t.receiveObject(c, m); err != nil {
		_ = writeMessage(c, message{Type: "error", Error: err.Error()})
		return
	}
	// An acknowledgement failure cannot safely undo a completed publication.
	_ = writeMessage(c, message{Type: "ok", NodeID: t.nodeID, ID: m.ID})
}

// FetchFrom checks the source on automatic downloads. Manual fetches
// leave expected empty and still require a matching object ID and digest.
func (t Peer) FetchFrom(ctx context.Context, addr, id, expected string) error {
	return t.fetch(ctx, addr, id, expected, -1)
}

// FetchSized is FetchFrom for an object whose size is already known.
func (t Peer) FetchSized(ctx context.Context, addr, id, expected string, size int64) error {
	return t.fetch(ctx, addr, id, expected, size)
}

// fetch accepts any size when size is negative.
func (t Peer) fetch(ctx context.Context, addr, id, expected string, size int64) error {
	return peerconn.Transfer(ctx, addr, t.dial, func(c io.ReadWriter) error {
		if err := writeMessage(c, message{Type: "get", NodeID: t.nodeID, ID: id}); err != nil {
			return err
		}
		m, err := readMessage(c)
		if err != nil {
			return err
		}
		if m.Type == "object" && expected != "" && m.NodeID != expected {
			return ErrSourceChanged
		}
		if m.Type == "error" {
			switch m.Error {
			case "not paired":
				return ErrNotPaired
			case "not published":
				return ErrNotPublished
			}
		}
		if m.Type != "object" || m.ID != id {
			return fmt.Errorf("%w: %s", ErrFetchRejected, m.Error)
		}
		if size >= 0 && m.Size != size {
			return fmt.Errorf("%w: unexpected size", ErrFetchRejected)
		}
		return t.receiveObject(c, m)
	})
}
