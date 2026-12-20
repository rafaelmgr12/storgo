package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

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
	var m message
	if err := json.Unmarshal(b, &m); err != nil {
		return message{}, fmt.Errorf("decode message: %w", err)
	}
	if m.Type == "" {
		return message{}, errors.New("missing message type")
	}
	return m, nil
}
