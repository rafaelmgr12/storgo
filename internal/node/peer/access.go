package peer

import (
	"context"
	"encoding/hex"
	"errors"
	"io"

	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Authorization is what one pairing allows a key to do.
type Authorization struct {
	PairingID string // Sender of the receipts.
	NodeID    string // The only ID that the key may claim.
	FolderID  string // The only folder that it may read.
}

// Authorizer returns an error unless a key is paired right now.
type Authorizer interface {
	Authorize(ctx context.Context, fingerprint string) (Authorization, error)
}

// Publisher reports whether a folder offers an object right now.
type Publisher interface {
	IsPublished(ctx context.Context, folderID, objectID string) (bool, error)
}

// Pairer approves a key that sends the secret of an open invite. It returns
// nil only after the key has access.
type Pairer interface {
	Pair(ctx context.Context, fingerprint, nodeID string, secret []byte) error
}

var (
	// ErrPairingRefused means that a code does not work and never will.
	ErrPairingRefused = errors.New("pairing refused")
	// ErrPairingIgnored closes the connection without an answer.
	ErrPairingIgnored = errors.New("pairing ignored")
)

// Access decides what the peers of a paired node may do. Any error denies it.
type Access struct {
	Authorizer Authorizer
	Publisher  Publisher
	Pairer     Pairer
}

// ServeKey handles one request of a peer that proved its key. Unlike Serve, it
// asks access about every request, and its errors reveal nothing about the
// node. The caller owns the connection.
func (t Peer) ServeKey(ctx context.Context, access Access, fingerprint string, c io.ReadWriter) {
	raw, err := p2p.ReadFrame(c)
	if err != nil {
		return
	}
	m, err := decodeMessage(raw)
	if err != nil {
		return
	}
	fail := func(reason string) { _ = writeMessage(c, message{Type: "error", Error: reason}) }
	if m.Type == "pair" {
		t.servePair(ctx, access.Pairer, fingerprint, c, raw)
		return
	}
	auth, err := access.Authorizer.Authorize(ctx, fingerprint)
	if err != nil {
		fail("not paired")
		return
	}
	switch m.Type {
	case "folder", "folder_unconfirmed", "folder_receipt":
		if m.NodeID != auth.NodeID {
			fail("not paired")
			return
		}
		t.folderDest, t.receiptsFrom = auth.NodeID, auth.PairingID
		if m.Type == "folder_receipt" {
			t.serveReceipt(ctx, c, raw)
		} else {
			t.serveFolder(ctx, c, raw)
		}
	case "get":
		// One answer for every object that is not published.
		if ok, err := access.Publisher.IsPublished(ctx, auth.FolderID, m.ID); err != nil || !ok {
			fail("not published")
			return
		}
		r, size, err := t.open(m.ID)
		if err != nil {
			fail("object unavailable")
			return
		}
		defer r.Close()
		_ = t.sendBody(c, m.ID, r, size)
	default:
		fail("unknown request")
	}
}

func (t Peer) servePair(ctx context.Context, pairer Pairer, fingerprint string, c io.Writer, raw []byte) {
	m := folderFields(raw, 3)
	var nodeID, text string
	err := ErrPairingRefused
	if len(m) == 3 && field(m, "node_id", &nodeID) && field(m, "secret", &text) {
		if secret, decodeErr := hex.DecodeString(text); decodeErr == nil {
			err = pairer.Pair(ctx, fingerprint, nodeID, secret)
		}
	}
	switch {
	case err == nil:
		_ = writeMessage(c, message{Type: "pair_ok", NodeID: t.nodeID})
	case errors.Is(err, ErrPairingIgnored):
	case errors.Is(err, ErrPairingRefused):
		_ = writeMessage(c, message{Type: "error", Error: "pairing refused"})
	default:
		_ = writeMessage(c, message{Type: "error", Error: "pairing unavailable"})
	}
}
