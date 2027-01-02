package identity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rafaelmgr12/storgo/internal/privatefile"
)

// ErrOpenMode means that a node has nothing to reset or leave.
var ErrOpenMode = errors.New("the node is not in paired mode")

// Stopped is the locked data directory of a node in paired mode that does not
// run. Its changes can be interrupted and repeated. None of them leaves a node
// that starts in open mode with an old pairing.
type Stopped struct {
	root string
	lock *os.File
}

// LockStopped locks root. It fails if a node uses it, and returns ErrOpenMode
// if it has neither the marker nor a key.
func LockStopped(root string) (*Stopped, error) {
	if err := wantPaired(root); err != nil {
		return nil, err // Without creating a lock in an open node.
	}
	l, err := lock(root)
	if err != nil {
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	// Another command can have finished meanwhile.
	if err := wantPaired(root); err != nil {
		return nil, errors.Join(err, l.Close())
	}
	return &Stopped{root: root, lock: l}, nil
}

func wantPaired(root string) error {
	if _, err := read(nodeIDPath(root)); errors.Is(err, errPaired) {
		return nil
	}
	_, err := os.Lstat(keyPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		return ErrOpenMode
	}
	return err
}

// Reset gives the node a new key and node ID. Call it after every trace of the
// old identity is gone, because the node can start after it.
func (s *Stopped) Reset() error {
	if err := privatefile.MkdirAll(CredentialsDir(s.root)); err != nil {
		return fmt.Errorf("credentials directory: %w", err)
	}
	if _, err := createKey(s.root, newID()); err != nil {
		return fmt.Errorf("create node key: %w", err)
	}
	return commit(s.root)
}

// DeleteCredentials deletes the key and every other secret. The node then
// starts in no mode until Leave or Reset.
func (s *Stopped) DeleteCredentials() error {
	// Without the marker, a missing key would look like a new node.
	if err := commit(s.root); err != nil {
		return err
	}
	return errors.Join(os.RemoveAll(CredentialsDir(s.root)), syncDir(s.root))
}

// Leave returns the node to open mode with a new node ID. It refuses while a
// key exists.
func (s *Stopped) Leave() error {
	if _, err := os.Lstat(keyPath(s.root)); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(errors.New("the node still has a key"), err)
	}
	if err := privatefile.Write(nodeIDPath(s.root), []byte(newID()+"\n")); err != nil {
		return fmt.Errorf("leave paired mode: %w", err)
	}
	return nil
}

// Close releases the lock.
func (s *Stopped) Close() error { return s.lock.Close() }

func nodeIDPath(root string) string { return filepath.Join(root, "node-id") }

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
