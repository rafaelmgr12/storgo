package pull

import (
	"context"
	"errors"
	"fmt"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// Source is where a destination reads its folder.
type Source struct {
	Addr, NodeID string
	Peer         peer.Peer
}

// Folder adapts the peer protocol to the destination role of folder sync. It
// asks for the source before each request, so that a change needs no restart.
func Folder(source func(context.Context) (Source, error)) folder.Remote { return folderRemote(source) }

type folderRemote func(context.Context) (Source, error)

func (r folderRemote) with(ctx context.Context, fn func(Source) error) error {
	s, err := r(ctx)
	if err == nil {
		err = fn(s)
	}
	return folderError(err)
}

func (r folderRemote) List(ctx context.Context, after string) (folder.Page, error) {
	var p folder.Page
	err := r.with(ctx, func(s Source) (err error) {
		p, err = s.Peer.FolderPage(ctx, s.Addr, s.NodeID, after)
		return err
	})
	return p, err
}

func (r folderRemote) Unconfirmed(ctx context.Context, after string) (folder.Page, error) {
	var p folder.Page
	err := r.with(ctx, func(s Source) (err error) {
		p, err = s.Peer.UnconfirmedPage(ctx, s.Addr, s.NodeID, after)
		return err
	})
	return p, err
}

func (r folderRemote) Fetch(ctx context.Context, e folder.Entry) error {
	return r.with(ctx, func(s Source) error { return s.Peer.FetchSized(ctx, s.Addr, e.ObjectID, s.NodeID, e.Size) })
}

func (r folderRemote) Confirm(ctx context.Context, receipt folder.Receipt) error {
	return r.with(ctx, func(s Source) error { return s.Peer.SendReceipt(ctx, s.Addr, s.NodeID, receipt) })
}

// folderError keeps the cause, which can be a full disk on this node.
func folderError(err error) error {
	for _, m := range []struct{ from, to error }{
		{peer.ErrSourceChanged, folder.ErrIdentity},
		{peerconn.ErrPeerKey, folder.ErrIdentity},
		{peer.ErrNotPaired, folder.ErrNotPaired},
		{peer.ErrNotPublished, folder.ErrChanged},
		{peer.ErrBadFolderReply, folder.ErrProtocol},
		{peer.ErrFolderUnavailable, folder.ErrUnavailable},
		{peer.ErrFetchRejected, folder.ErrObject},
		{store.ErrIntegrity, folder.ErrObject},
	} {
		if errors.Is(err, m.from) {
			return fmt.Errorf("%w: %w", m.to, err)
		}
	}
	return err
}
