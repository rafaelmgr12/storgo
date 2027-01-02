package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/store"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

var (
	// ErrFolderUnavailable means that the peer offers no folder to this node.
	// Older nodes give the same result.
	ErrFolderUnavailable = errors.New("folder unavailable")
	ErrBadFolderReply    = errors.New("invalid folder response")
)

// FolderSource serves the entries of one folder and records its receipts.
type FolderSource interface {
	Page(ctx context.Context, after string) (folder.Page, error)
	Unconfirmed(ctx context.Context, after string) (folder.Page, error)
	Confirm(ctx context.Context, from string, r folder.Receipt) error
}

// WithFolder returns a copy of t that offers source to the node named dest.
func (t Peer) WithFolder(source FolderSource, dest string) Peer {
	t.folder, t.folderDest, t.receiptsFrom = source, dest, dest
	return t
}

type folderRequest struct {
	Type   string `json:"type"`
	NodeID string `json:"node_id"`
	After  string `json:"after,omitempty"`
}

type folderEntry struct {
	Path     string `json:"path"`
	Revision int64  `json:"revision"`
	ObjectID string `json:"object_id"`
	Size     int64  `json:"size"`
}

type folderPage struct {
	Type     string        `json:"type"`
	NodeID   string        `json:"node_id"`
	FolderID string        `json:"folder_id"`
	Entries  []folderEntry `json:"entries"`
	Next     *string       `json:"next_cursor"`
}

type folderReceipt struct {
	Type     string `json:"type"`
	NodeID   string `json:"node_id"`
	FolderID string `json:"folder_id"`
	Path     string `json:"path"`
	Revision int64  `json:"revision"`
	ObjectID string `json:"object_id"`
	Outcome  string `json:"outcome"`
	Reason   string `json:"reason"`
}

// encodeFolder leaves <, > and & as they are. Each byte of a valid path then
// takes at most two, which keeps a full page below the frame limit.
func encodeFolder(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// folderFields also rejects invalid UTF-8, which json.Unmarshal would replace.
func folderFields(raw []byte, limit int) map[string]json.RawMessage {
	if !utf8.Valid(raw) {
		return nil
	}
	m, err := fields(raw, limit)
	if err != nil {
		return nil
	}
	return m
}

// field decodes a required value. A null would leave out unchanged.
func field(m map[string]json.RawMessage, key string, out any) bool {
	raw, ok := m[key]
	return ok && string(raw) != "null" && json.Unmarshal(raw, out) == nil
}

func (t Peer) serveFolder(ctx context.Context, c io.Writer, raw []byte) {
	fail := func(reason string) { _ = writeMessage(c, message{Type: "error", Error: reason}) }
	m := folderFields(raw, 3)
	var kind, id, after string
	if t.folder == nil || !field(m, "node_id", &id) || id != t.folderDest {
		fail("folder unavailable")
		return
	}
	valid := field(m, "type", &kind) && (kind == "folder" || kind == "folder_unconfirmed")
	if len(m) == 3 {
		valid = valid && field(m, "after", &after) && folder.ValidPath(after)
	}
	if !valid {
		fail("invalid cursor")
		return
	}
	list := t.folder.Page
	if kind == "folder_unconfirmed" {
		list = t.folder.Unconfirmed
	}
	p, err := list(ctx, after)
	if err != nil {
		fail("folder unavailable")
		return
	}
	reply := folderPage{Type: "folder_page", NodeID: t.nodeID, FolderID: p.FolderID, Entries: make([]folderEntry, 0, len(p.Entries))}
	for _, e := range p.Entries {
		reply.Entries = append(reply.Entries, folderEntry(e))
	}
	if p.Next != "" {
		reply.Next = &p.Next
	}
	if b, err := encodeFolder(reply); err == nil {
		_ = p2p.WriteFrame(c, b)
	}
}

func (t Peer) serveReceipt(ctx context.Context, c io.Writer, raw []byte) {
	fail := func(reason string) { _ = writeMessage(c, message{Type: "error", Error: reason}) }
	m := folderFields(raw, 8)
	var kind, id string
	if t.folder == nil || !field(m, "node_id", &id) || id != t.folderDest {
		fail("folder unavailable")
		return
	}
	var r folder.Receipt
	if len(m) != 8 || !field(m, "type", &kind) || !field(m, "folder_id", &r.FolderID) ||
		!field(m, "path", &r.Path) || !field(m, "revision", &r.Revision) || !field(m, "object_id", &r.ObjectID) ||
		!field(m, "outcome", &r.Outcome) || !field(m, "reason", &r.Reason) {
		fail("unknown revision")
		return
	}
	switch err := t.folder.Confirm(ctx, t.receiptsFrom, r); {
	case err == nil:
		_ = writeMessage(c, message{Type: "folder_receipt_ok", NodeID: t.nodeID})
	case errors.Is(err, folder.ErrUnknownRevision):
		fail("unknown revision")
	default:
		fail("folder unavailable")
	}
}

// FolderPage requests the entries after a path and validates the whole page
// against the expected source.
func (t Peer) FolderPage(ctx context.Context, addr, expected, after string) (folder.Page, error) {
	return t.folderPage(ctx, "folder", addr, expected, after)
}

// UnconfirmedPage is like FolderPage, but lists only the entries without a
// final outcome. An older source answers with ErrFolderUnavailable.
func (t Peer) UnconfirmedPage(ctx context.Context, addr, expected, after string) (folder.Page, error) {
	return t.folderPage(ctx, "folder_unconfirmed", addr, expected, after)
}

func (t Peer) folderPage(ctx context.Context, kind, addr, expected, after string) (folder.Page, error) {
	req, err := encodeFolder(folderRequest{Type: kind, NodeID: t.nodeID, After: after})
	if err != nil {
		return folder.Page{}, err
	}
	raw, err := call(ctx, addr, t.dial, req)
	if err != nil {
		return folder.Page{}, err
	}
	return decodeFolderPage(raw, expected, after)
}

// folderReply returns the fields of a reply of the wanted type and size.
func folderReply(raw []byte, want, expected string, size int) (map[string]json.RawMessage, error) {
	m := folderFields(raw, size)
	var kind, id, reason string
	if !field(m, "type", &kind) {
		return nil, ErrBadFolderReply
	}
	if kind == "error" && field(m, "error", &reason) {
		switch reason {
		case "folder unavailable", "unknown request":
			return nil, ErrFolderUnavailable
		case "unknown revision":
			return nil, folder.ErrUnknownRevision
		case "not paired":
			return nil, ErrNotPaired
		}
	}
	if kind != want || len(m) != size {
		return nil, ErrBadFolderReply
	}
	if !field(m, "node_id", &id) || id != expected {
		return nil, ErrSourceChanged
	}
	return m, nil
}

func decodeFolderPage(raw []byte, expected, after string) (folder.Page, error) {
	m, err := folderReply(raw, "folder_page", expected, 5)
	if err != nil {
		return folder.Page{}, err
	}
	var p folder.Page
	var entries []json.RawMessage
	if !field(m, "folder_id", &p.FolderID) || !store.ValidObjectID(p.FolderID) ||
		!field(m, "entries", &entries) || len(entries) > folder.PageSize {
		return folder.Page{}, ErrBadFolderReply
	}
	prev := after
	for _, raw := range entries {
		e, ok := decodeEntry(raw)
		if !ok || e.Path <= prev {
			return folder.Page{}, ErrBadFolderReply
		}
		prev = e.Path
		p.Entries = append(p.Entries, e)
	}
	if string(m["next_cursor"]) != "null" {
		if len(entries) != folder.PageSize || !field(m, "next_cursor", &p.Next) || p.Next != prev {
			return folder.Page{}, ErrBadFolderReply
		}
	}
	return p, nil
}

func decodeEntry(raw []byte) (folder.Entry, bool) {
	m := folderFields(raw, 4)
	var e folder.Entry
	ok := field(m, "path", &e.Path) && field(m, "revision", &e.Revision) &&
		field(m, "object_id", &e.ObjectID) && field(m, "size", &e.Size)
	return e, ok && folder.ValidPath(e.Path) && e.Revision > 0 && store.ValidObjectID(e.ObjectID) && validTransferSize(e.Size)
}

// SendReceipt returns nil only after the expected source committed r.
func (t Peer) SendReceipt(ctx context.Context, addr, expected string, r folder.Receipt) error {
	req, err := encodeFolder(folderReceipt{
		Type: "folder_receipt", NodeID: t.nodeID, FolderID: r.FolderID, Path: r.Path,
		Revision: r.Revision, ObjectID: r.ObjectID, Outcome: r.Outcome, Reason: r.Reason,
	})
	if err != nil {
		return err
	}
	raw, err := call(ctx, addr, t.dial, req)
	if err != nil {
		return err
	}
	_, err = folderReply(raw, "folder_receipt_ok", expected, 2)
	return err
}
