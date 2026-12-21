package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/store"
)

var _ transferStore = (*store.ObjectStore)(nil)

const operationTimeout = 30 * time.Second

// Node provides explicit-peer object replication over TCP. Node IDs are not
// authenticated; use only on a trusted network. Automatic discovery and repair
// are not provided.
type Node struct {
	ID            string
	root          string
	store         *store.ObjectStore
	listener      net.Listener
	mu            sync.Mutex
	replication   ReplicationStats
	connections   map[net.Conn]struct{}
	closed        bool
	acceptStopped bool
	wg            sync.WaitGroup
	slots         chan struct{}
}

// New starts a node listening on addr. Close it when no longer needed.
func New(root, addr string) (*Node, error) {
	id, err := LoadIdentity(root)
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	n := &Node{
		ID:          id,
		root:        root,
		store:       store.NewObjectStore(filepath.Join(root, "storage")),
		listener:    l,
		connections: make(map[net.Conn]struct{}),
		slots:       make(chan struct{}, 32),
	}
	n.wg.Add(1)
	go n.accept()
	return n, nil
}

func (n *Node) Addr() string { return n.listener.Addr().String() }

// Ready reports whether the node is open and its data directory is available.
// It does not check peer availability or guarantee that writes will succeed.
func (n *Node) Ready() error {
	n.mu.Lock()
	closed := n.closed || n.acceptStopped
	n.mu.Unlock()
	if closed {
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

func (n *Node) accept() {
	defer n.wg.Done()
	defer func() { n.mu.Lock(); n.acceptStopped = true; n.mu.Unlock() }()
	for {
		c, err := n.listener.Accept()
		if err != nil {
			return
		}
		select {
		case n.slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			<-n.slots
			c.Close()
			return
		}
		n.connections[c] = struct{}{}
		n.wg.Add(1)
		n.mu.Unlock()
		go func() {
			defer n.wg.Done()
			defer func() { n.mu.Lock(); delete(n.connections, c); n.mu.Unlock(); c.Close(); <-n.slots }()
			_ = c.SetDeadline(time.Now().Add(operationTimeout))
			n.transfers().serve(c)
		}()
	}
}

// Close stops accepting requests and closes in-flight server connections.
func (n *Node) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	err := n.listener.Close()
	for c := range n.connections {
		c.Close()
	}
	n.mu.Unlock()
	n.wg.Wait()
	return err
}

// Put writes a local object and returns its content identifier.
func (n *Node) Put(r io.Reader) (string, error)      { return n.store.Put(r) }
func (n *Node) Get(id string) (io.ReadCloser, error) { return n.store.Get(id) }

func dial(ctx context.Context, addr string) (net.Conn, error) {
	c, err := (&net.Dialer{Timeout: operationTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(operationTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := c.SetDeadline(deadline); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// transfers binds the current identity and store without keeping a second
// copy of the node configuration or giving the protocol access to Node.
func (n *Node) transfers() transfer {
	return transfer{nodeID: n.ID, store: n.store, dial: dial}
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
