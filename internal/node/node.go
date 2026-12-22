package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
)

var _ transferStore = (*store.ObjectStore)(nil)

// Node provides explicit-peer object replication over TCP. Node IDs are not
// authenticated; use only on a trusted network. Automatic discovery and repair
// are not provided.
type Node struct {
	ID       string
	root     string
	store    *store.ObjectStore
	listener *peerconn.Listener

	mu          sync.Mutex
	replication ReplicationStats
}

// New starts a node listening on addr. Close it when no longer needed.
func New(root, addr string) (*Node, error) {
	id, err := LoadIdentity(root)
	if err != nil {
		return nil, err
	}
	n := &Node{
		ID:    id,
		root:  root,
		store: store.NewObjectStore(filepath.Join(root, "storage")),
	}
	l, err := peerconn.Listen(addr, func(_ context.Context, rw io.ReadWriter) {
		n.transfers().serve(rw)
	})
	if err != nil {
		return nil, err
	}
	n.listener = l
	return n, nil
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
func (n *Node) Close() error { return n.listener.Close() }

// Put writes a local object and returns its content identifier.
func (n *Node) Put(r io.Reader) (string, error)      { return n.store.Put(r) }
func (n *Node) Get(id string) (io.ReadCloser, error) { return n.store.Get(id) }

// transfers binds the current identity and store without keeping a second
// copy of the node configuration or giving the protocol access to Node.
func (n *Node) transfers() transfer {
	return transfer{nodeID: n.ID, store: n.store, dial: peerconn.DialTCP}
}

// PeerID contacts an explicitly configured peer. It does not authenticate it.
func (n *Node) PeerID(ctx context.Context, addr string) (string, error) {
	return n.transfers().peerID(ctx, addr)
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
	err := n.transfers().replicate(ctx, addr, id)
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
	return n.transfers().fetch(ctx, addr, id)
}
