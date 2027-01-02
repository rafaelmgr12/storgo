// Package identity keeps the identifier and the key of a node on disk.
package identity

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Load returns a stable random node identifier for root. It is an
// identifier, not a credential: it does not authenticate a peer. It refuses a
// node in paired mode, which must not open a port without authentication.
func Load(root string) (string, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(root, "node-id")
	id, err := read(path)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// Without node-id, only the key shows that the node was paired.
	if _, err := os.Lstat(keyPath(root)); !errors.Is(err, os.ErrNotExist) {
		return "", errors.Join(errors.New("node-id is missing next to a node key"), err)
	}
	id = newID()
	f, err := os.CreateTemp(root, ".node-id-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := io.WriteString(f, id+"\n"); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Link(f.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return read(path)
		}
		return "", err
	}
	dir, err := os.Open(root)
	if err != nil {
		return "", err
	}
	syncErr := dir.Sync()
	closeErr := dir.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return "", fmt.Errorf("sync identity directory: %w", err)
	}
	return id, nil
}

func read(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 66))
	if err != nil {
		return "", err
	}
	id := strings.TrimSuffix(string(b), "\n")
	if id == marker {
		return "", errPaired
	}
	if !validID(id) {
		return "", fmt.Errorf("invalid node identity")
	}
	return id, nil
}

func validID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// newID returns 32 random bytes in hexadecimal.
func newID() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // It never fails since Go 1.24.
	return hex.EncodeToString(b[:])
}
