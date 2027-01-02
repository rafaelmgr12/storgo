package identity

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/rafaelmgr12/storgo/internal/privatefile"
)

// marker replaces the node ID in node-id once the node is in paired mode. No
// version accepts it as an ID, so older ones refuse to start.
const marker = "paired"

var errPaired = errors.New("the node is in paired mode: set security to paired, or run storgod leave-paired-mode")

// Paired is the identity of a node in paired mode. It holds the lock on the
// data directory until Close.
type Paired struct {
	NodeID string
	Key    ed25519.PrivateKey

	root string
	lock *os.File
}

// OpenPaired locks root and loads its key. A node that is not in paired mode
// yet gets a key for its current ID, and stays in open mode until Commit. It
// never replaces a missing or damaged key of a node in paired mode.
func OpenPaired(root string) (*Paired, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	l, err := lock(root)
	if err != nil {
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	p := &Paired{root: root, lock: l}
	if p.NodeID, p.Key, err = loadPaired(root); err != nil {
		return nil, errors.Join(err, p.Close())
	}
	return p, nil
}

func loadPaired(root string) (string, ed25519.PrivateKey, error) {
	plainID, err := read(nodeIDPath(root))
	if err != nil && !errors.Is(err, errPaired) && !errors.Is(err, fs.ErrNotExist) {
		return "", nil, err
	}
	entered := errors.Is(err, errPaired)
	if err := privatefile.MkdirAll(CredentialsDir(root)); err != nil {
		return "", nil, fmt.Errorf("credentials directory: %w", err)
	}

	nodeID, key, err := readKey(root)
	switch {
	case err == nil && plainID != "" && plainID != nodeID:
		return "", nil, errors.New("credentials belong to another node ID")
	case err == nil:
		return nodeID, key, nil
	case entered || !errors.Is(err, fs.ErrNotExist):
		return "", nil, fmt.Errorf("read node key: %w: restore it or run storgod reset-identity", err)
	}
	if plainID == "" {
		plainID = newID()
	}
	if key, err = createKey(root, plainID); err != nil {
		return "", nil, fmt.Errorf("create node key: %w", err)
	}
	return plainID, key, nil
}

// Commit puts the node in paired mode for good. Call it after every other
// credential is stored and before any listener opens. Repeating it is safe.
func (p *Paired) Commit() error { return commit(p.root) }

func commit(root string) error {
	path := nodeIDPath(root)
	if _, err := read(path); errors.Is(err, errPaired) {
		return nil
	}
	if err := privatefile.Write(path, []byte(marker+"\n")); err != nil {
		return fmt.Errorf("enter paired mode: %w", err)
	}
	return nil
}

// Close releases the lock.
func (p *Paired) Close() error { return p.lock.Close() }
