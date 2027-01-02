// Package node coordinates storage, peer service and replication.
package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/node/pull"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
)

var _ peer.Store = (*store.ObjectStore)(nil)

// Node provides explicit-peer object replication over TCP. In open mode, node
// IDs are not authenticated; use it only on a trusted network. Automatic discovery and repair
// are not provided.
type Node struct {
	ID         string
	root       string
	store      *store.ObjectStore
	listener   *peerconn.Listener
	publisher  *publisher
	cancelPull context.CancelFunc
	pullDone   chan struct{}
	folder     folderSync
	paired     *pairedMode // Nil in open mode.

	mu          sync.Mutex
	replication ReplicationStats
}

// New starts a node listening on addr. Close it when no longer needed.
func New(root, addr string) (*Node, error) {
	return NewWithOptions(context.Background(), root, addr, Options{})
}

type Options struct {
	PublishCatalog   bool
	PullFrom, PullID string
	// SyncSource and SyncToID publish a folder to one node.
	SyncSource, SyncToID string
	// SyncDest, SyncFrom and SyncFromID receive the folder of one node.
	SyncDest, SyncFrom, SyncFromID string
	Logger                         *slog.Logger
	// Paired accepts only keys that were approved, over TLS. SyncSource or
	// SyncDest then selects the role, and every other option must be empty.
	Paired bool
}

// NewWithOptions enables only the explicitly configured roles.
func NewWithOptions(ctx context.Context, root, addr string, opts Options) (*Node, error) {
	if opts.Paired {
		return newPaired(ctx, root, addr, opts)
	}
	id, err := identity.Load(root)
	if err != nil {
		return nil, err
	}
	if err := pull.Validate(opts.PullFrom, opts.PullID, id); err != nil {
		return nil, err
	}
	if err := opts.validateSync(root, id); err != nil {
		return nil, err
	}
	n := &Node{
		ID:    id,
		root:  root,
		store: store.NewObjectStore(filepath.Join(root, "storage")),
	}
	if opts.PublishCatalog {
		db, count, err := catalog.Open(ctx, root, n.store, peer.MaxObjectSize)
		if err != nil {
			return nil, err
		}
		n.publisher = &publisher{db: db}
		if count > 0 {
			logger := opts.Logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Warn("catalog objects unavailable", "count", count)
		}
	}
	if err := n.openFolder(ctx, opts); err != nil {
		return nil, errors.Join(err, n.publisher.close())
	}
	l, err := peerconn.Listen(addr, func(call context.Context, rw io.ReadWriter) {
		n.transfers().Serve(call, rw)
	})
	if err != nil {
		return nil, errors.Join(err, n.folder.close(), n.publisher.close())
	}
	n.listener = l
	if opts.PullFrom != "" {
		n.startPull(ctx, opts)
	}
	n.folder.start(ctx)
	return n, nil
}

func (n *Node) startPull(parent context.Context, opts Options) {
	ctx, cancel := context.WithCancel(parent)
	n.cancelPull = cancel
	m := pull.New(opts.PullFrom, opts.PullID, n.transfers(), n.store, opts.Logger)
	n.pullDone = make(chan struct{})
	go func() {
		defer close(n.pullDone)
		m.Run(ctx)
	}()
}

func (n *Node) Addr() string { return n.listener.Addr() }

// Ready reports whether the node is open and its data directory is available.
// It does not check peer availability or guarantee that writes will succeed.
func (n *Node) Ready() error {
	if n.listener == nil || !n.listener.Ready() {
		return errors.New("node closed")
	}
	info, err := os.Stat(n.root)
	if err != nil {
		return fmt.Errorf("node data directory: %w", err)
	}
	if !info.IsDir() {
		return errors.New("node data path is not a directory")
	}
	return nil
}

// Close stops admission and waits for in-flight server connections to exit.
func (n *Node) Close() error {
	if n.cancelPull != nil {
		n.cancelPull()
	}
	n.folder.stop()
	var err error
	if n.listener != nil {
		err = n.listener.Close()
	}
	if n.pullDone != nil {
		<-n.pullDone
	}
	return errors.Join(err, n.folder.close(), n.publisher.close(), n.paired.close())
}

// Put writes a local object and returns its content identifier.
func (n *Node) Put(r io.Reader) (string, error)      { return n.store.Put(r) }
func (n *Node) Get(id string) (io.ReadCloser, error) { return n.store.Get(id) }

// transfers binds the current identity and store for inbound dispatch
// and outbound object transfers.
func (n *Node) transfers() peer.Peer {
	var reader peer.CatalogReader
	if n.publisher != nil {
		reader = n.publisher.db
	}
	p := peer.New(n.ID, n.store, reader)
	if n.folder.source != nil {
		p = p.WithFolder(n.folder.source, n.folder.toID)
	}
	if n.paired != nil {
		p = p.WithDial(noPlainDial)
	}
	return p
}

// PeerID requests the ID claimed by a peer. It does not authenticate the peer.
func (n *Node) PeerID(ctx context.Context, addr string) (string, error) {
	return n.transfers().PeerID(ctx, addr)
}

// ReplicationStats counts completed outbound pushes over a node's lifetime.
type ReplicationStats struct {
	Successes uint64
	Failures  uint64
}

// ReplicationStats returns a snapshot of direct and reconciliation pushes.
func (n *Node) ReplicationStats() ReplicationStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.replication
}

// Replicate sends one existing local object to one explicitly configured peer.
func (n *Node) Replicate(ctx context.Context, addr, id string) error {
	err := n.transfers().Replicate(ctx, addr, id)
	n.mu.Lock()
	if err == nil {
		n.replication.Successes++
	} else {
		n.replication.Failures++
	}
	n.mu.Unlock()
	return err
}

// Fetch retrieves and verifies an object before publishing it locally.
func (n *Node) Fetch(ctx context.Context, addr, id string) error {
	return n.transfers().FetchFrom(ctx, addr, id, "")
}
