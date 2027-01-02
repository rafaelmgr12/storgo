// Package peer implements the object protocol over borrowed v1 streams.
package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// A connection carries one request and its response. Object bytes, when
// present, immediately follow the control frame and have the declared length.
type message struct {
	Type   string `json:"type"`
	NodeID string `json:"node_id,omitempty"`
	ID     string `json:"id,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Error  string `json:"error,omitempty"`
	Secret string `json:"secret,omitempty"` // Only in a pair request.
}

func writeMessage(w io.Writer, m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return p2p.WriteFrame(w, b)
}

func readMessage(r io.Reader) (message, error) {
	b, err := p2p.ReadFrame(r)
	if err != nil {
		return message{}, err
	}
	return decodeMessage(b)
}

// call sends one message over a new connection and returns the reply.
func call(ctx context.Context, addr string, dial peerconn.DialFunc, msg []byte) (reply []byte, err error) {
	err = peerconn.Exchange(ctx, addr, dial, func(rw io.ReadWriter) error {
		if err := p2p.WriteFrame(rw, msg); err != nil {
			return err
		}
		reply, err = p2p.ReadFrame(rw)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("call peer %s: %w", addr, err)
	}
	return reply, nil
}

func decodeMessage(b []byte) (message, error) {
	var m message
	if err := json.Unmarshal(b, &m); err != nil {
		return message{}, fmt.Errorf("decode message: %w", err)
	}
	if m.Type == "" {
		return message{}, errors.New("missing message type")
	}
	return m, nil
}

// PeerID requests the ID claimed by an explicitly configured peer.
// A successful hello does not authenticate the peer.
func (p Peer) PeerID(ctx context.Context, addr string) (string, error) {
	req, err := json.Marshal(message{Type: "hello", NodeID: p.nodeID})
	if err != nil {
		return "", err
	}
	reply, err := call(ctx, addr, p.dial, req)
	if err != nil {
		return "", err
	}
	m, err := decodeMessage(reply)
	if err != nil {
		return "", err
	}
	if m.Type != "ok" || m.NodeID == "" {
		return "", errors.New("invalid hello response")
	}
	return m.NodeID, nil
}
