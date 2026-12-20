package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

const maxObjectSize int64 = 64 << 20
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
	n := &Node{ID: id, root: root, store: store.NewObjectStore(filepath.Join(root, "storage")), listener: l, connections: make(map[net.Conn]struct{}), slots: make(chan struct{}, 32)}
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
			n.serve(c)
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

func (n *Node) serve(c net.Conn) {
	m, err := readMessage(c)
	if err != nil {
		return
	}
	switch m.Type {
	case "hello":
		_ = writeMessage(c, message{Type: "ok", NodeID: n.ID})
	case "put":
		if err := n.receiveObject(c, m); err != nil {
			_ = writeMessage(c, message{Type: "error", Error: err.Error()})
			return
		}
		_ = writeMessage(c, message{Type: "ok", NodeID: n.ID, ID: m.ID})
	case "get":
		if err := n.sendObject(c, m.ID); err != nil {
			return
		}
	default:
		_ = writeMessage(c, message{Type: "error", Error: "unknown request"})
	}
}

func (n *Node) receiveObject(r io.Reader, m message) error {
	if m.Size < 0 || m.Size > maxObjectSize {
		return errors.New("invalid object size")
	}
	tmp, err := os.CreateTemp(n.root, ".incoming-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tmp, h), r, m.Size); err != nil {
		return fmt.Errorf("receive object: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != m.ID {
		return errors.New("object hash mismatch")
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	id, err := n.store.Put(tmp)
	if err != nil {
		return err
	}
	if id != m.ID {
		return errors.New("stored object hash mismatch")
	}
	return nil
}

func (n *Node) sendObject(c net.Conn, id string) error {
	if err := n.store.Verify(id); err != nil {
		_ = writeMessage(c, message{Type: "error", Error: err.Error()})
		return err
	}
	r, err := n.store.Get(id)
	if err != nil {
		_ = writeMessage(c, message{Type: "error", Error: err.Error()})
		return err
	}
	defer r.Close()
	f, ok := r.(*os.File)
	if !ok {
		return errors.New("object is not a file")
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > maxObjectSize {
		_ = writeMessage(c, message{Type: "error", Error: "object too large"})
		return errors.New("object too large")
	}
	if err := writeMessage(c, message{Type: "object", ID: id, Size: info.Size(), NodeID: n.ID}); err != nil {
		return err
	}
	_, err = io.CopyN(c, r, info.Size())
	return err
}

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

// PeerID contacts an explicitly configured peer. It does not authenticate it.
func (n *Node) PeerID(ctx context.Context, addr string) (string, error) {
	c, err := dial(ctx, addr)
	if err != nil {
		return "", err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := writeMessage(c, message{Type: "hello", NodeID: n.ID}); err != nil {
		return "", err
	}
	m, err := readMessage(c)
	if err != nil {
		return "", err
	}
	if m.Type != "ok" || m.NodeID == "" {
		return "", errors.New("invalid hello response")
	}
	return m.NodeID, nil
}

// Replicate sends one existing local object to one explicitly configured peer.
func (n *Node) Replicate(ctx context.Context, addr, id string) error {
	if err := n.store.Verify(id); err != nil {
		return err
	}
	r, err := n.store.Get(id)
	if err != nil {
		return err
	}
	defer r.Close()
	f := r.(*os.File)
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > maxObjectSize {
		return errors.New("object too large")
	}
	c, err := dial(ctx, addr)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := writeMessage(c, message{Type: "put", NodeID: n.ID, ID: id, Size: info.Size()}); err != nil {
		return err
	}
	if _, err := io.CopyN(c, r, info.Size()); err != nil {
		return err
	}
	m, err := readMessage(c)
	if err != nil {
		return err
	}
	if m.Type != "ok" || m.ID != id {
		return fmt.Errorf("replication rejected: %s", m.Error)
	}
	return nil
}

// Fetch retrieves and verifies an object before publishing it locally.
func (n *Node) Fetch(ctx context.Context, addr, id string) error {
	c, err := dial(ctx, addr)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := writeMessage(c, message{Type: "get", NodeID: n.ID, ID: id}); err != nil {
		return err
	}
	m, err := readMessage(c)
	if err != nil {
		return err
	}
	if m.Type != "object" || m.ID != id {
		return fmt.Errorf("fetch rejected: %s", m.Error)
	}
	return n.receiveObject(c, m)
}
