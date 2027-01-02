package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"path/filepath"
	"time"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/node/pull"
	"github.com/rafaelmgr12/storgo/internal/pairing"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// joinInterval is the wait between two uses of a code that got no answer.
const joinInterval = 30 * time.Second

// pairedMode holds what only a node in paired mode has. At most one of source
// and dest is set.
type pairedMode struct {
	identity    *identity.Paired
	fingerprint string
	creds       *peerconn.Credentials
	db          *pairing.DB
	source      *sourcePairing
	dest        *destPairing
	cancel      context.CancelFunc
	done        chan struct{}
}

// newPaired starts a node in paired mode. The listener opens last, after the
// databases agree and the node can no longer start in open mode.
func newPaired(ctx context.Context, root, addr string, opts Options) (*Node, error) {
	if opts.PublishCatalog || opts.PullFrom != "" || opts.PullID != "" || opts.SyncToID != "" || opts.SyncFrom != "" || opts.SyncFromID != "" {
		return nil, errors.New("paired mode takes peers only from the pairing")
	}
	if opts.SyncSource != "" && opts.SyncDest != "" {
		return nil, errors.New("folder sync accepts either sync_source or sync_dest on one node")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	id, err := identity.OpenPaired(root)
	if err != nil {
		return nil, err
	}
	n := &Node{ID: id.NodeID, root: root, store: store.NewObjectStore(filepath.Join(root, "storage")), paired: &pairedMode{identity: id}}
	if err := n.startPaired(ctx, addr, opts); err != nil {
		return nil, errors.Join(err, n.Close())
	}
	return n, nil
}

func (n *Node) startPaired(ctx context.Context, addr string, opts Options) error {
	m := n.paired
	if err := m.openCredentials(ctx, n.root); err != nil {
		return err
	}
	if err := n.openPairedFolder(ctx, opts); err != nil {
		return err
	}
	if err := m.identity.Commit(); err != nil {
		return err
	}

	access := peer.Access{Authorizer: noPairing{}, Pairer: noPairing{}}
	if m.source != nil {
		access = peer.Access{Authorizer: m.source, Publisher: n.folder.source, Pairer: m.source}
	}
	l, err := peerconn.ListenTLS(addr, m.creds, func(call context.Context, key string, rw io.ReadWriter) {
		n.transfers().ServeKey(call, access, key, rw)
	})
	if err != nil {
		return err
	}
	n.listener = l
	if m.source != nil {
		m.source.conns = l // Only Revoke uses it, and nobody can call it yet.
	}
	n.folder.start(ctx)
	m.startJoining(ctx)
	return nil
}

// openCredentials opens the secrets besides the key and creates missing ones.
func (m *pairedMode) openCredentials(ctx context.Context, root string) (err error) {
	if m.creds, err = peerconn.NewCredentials(m.identity.Key); err != nil {
		return err
	}
	if m.fingerprint, err = identity.Fingerprint(m.identity.Key.Public()); err != nil {
		return err
	}
	if m.db, err = pairing.Open(ctx, pairingPath(root), m.fingerprint); err != nil {
		return err
	}
	_, err = apitoken.Read(TokenPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		return apitoken.Rotate(TokenPath(root))
	}
	return err
}

// openPairedFolder opens the configured role and lets folder.db follow the
// pairings.
func (n *Node) openPairedFolder(ctx context.Context, opts Options) (err error) {
	m := n.paired
	switch {
	case opts.SyncSource != "":
		if err := separateDirs(opts.SyncSource, n.root); err != nil {
			return err
		}
		if n.folder.source, err = folder.OpenPairedSource(ctx, n.root, opts.SyncSource, n.store, opts.Logger); err != nil {
			return fmt.Errorf("folder sync: %w", err)
		}
		m.source = &sourcePairing{fingerprint: m.fingerprint, db: m.db, inviter: pairing.NewInviter(m.db, n.ID),
			receipts: n.folder.source, log: opts.Logger, step: func(string) {}}
		if err := m.source.reconcile(ctx); err != nil {
			return fmt.Errorf("reconcile pairings: %w", err)
		}
	case opts.SyncDest != "":
		if err := separateDirs(opts.SyncDest, n.root); err != nil {
			return err
		}
		m.dest = &destPairing{db: m.db, creds: m.creds, peer: n.transfers(), log: opts.Logger}
		if n.folder.dest, err = folder.OpenDest(ctx, n.root, opts.SyncDest, n.store, pull.Folder(m.dest.source), opts.Logger); err != nil {
			return fmt.Errorf("folder sync: %w", err)
		}
	}
	return nil
}

func (m *pairedMode) startJoining(parent context.Context) {
	if m.dest == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	m.cancel, m.done = cancel, make(chan struct{})
	go func() {
		defer close(m.done)
		ticker := time.NewTicker(joinInterval)
		defer ticker.Stop()
		m.dest.run(ctx, ticker.C)
	}()
}

// close releases the lock last, after everything that it protects.
func (m *pairedMode) close() error {
	if m == nil {
		return nil
	}
	if m.cancel != nil {
		m.cancel()
		<-m.done
	}
	if m.source != nil {
		m.source.logIgnored()
	}
	var err error
	if m.db != nil {
		err = m.db.Close()
	}
	return errors.Join(err, m.identity.Close())
}

// noPairing refuses every key on a node that publishes no folder.
type noPairing struct{}

func (noPairing) Authorize(context.Context, string) (peer.Authorization, error) {
	return peer.Authorization{}, errNoAccess
}

func (noPairing) Pair(context.Context, string, string, []byte) error { return peer.ErrPairingRefused }

// noPlainDial keeps a request that names no key from leaving a paired node.
func noPlainDial(context.Context, string) (net.Conn, error) {
	return nil, errors.New("paired mode sends nothing without TLS")
}
