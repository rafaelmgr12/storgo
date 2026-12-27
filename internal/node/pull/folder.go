package pull

import (
	"context"
	"errors"
	"fmt"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// Folder adapts the peer protocol to the destination role of folder sync.
func Folder(addr, expected string, remote peer.Peer) folder.Remote {
	return folderRemote{addr: addr, expected: expected, peer: remote}
}

type folderRemote struct {
	addr, expected string
	peer           peer.Peer
}

func (r folderRemote) List(ctx context.Context, after string) (folder.Page, error) {
	p, err := r.peer.FolderPage(ctx, r.addr, r.expected, after)
	return p, folderError(err)
}

func (r folderRemote) Unconfirmed(ctx context.Context, after string) (folder.Page, error) {
	p, err := r.peer.UnconfirmedPage(ctx, r.addr, r.expected, after)
	return p, folderError(err)
}

func (r folderRemote) Fetch(ctx context.Context, e folder.Entry) error {
	return folderError(r.peer.FetchSized(ctx, r.addr, e.ObjectID, r.expected, e.Size))
}

func (r folderRemote) Confirm(ctx context.Context, receipt folder.Receipt) error {
	return folderError(r.peer.SendReceipt(ctx, r.addr, r.expected, receipt))
}

// folderError keeps the cause, which can be a full disk on this node.
func folderError(err error) error {
	for _, m := range []struct{ from, to error }{
		{peer.ErrSourceChanged, folder.ErrIdentity},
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
