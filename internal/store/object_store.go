package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var (
	ErrInvalidObjectID = errors.New("invalid object ID")
	ErrObjectNotFound  = errors.New("object not found")
	ErrIntegrity       = errors.New("object integrity check failed")
)

// ObjectStore stores immutable objects addressed by the SHA-256 of their bytes.
// Publication uses hard links, requiring a filesystem that supports atomic hard
// link creation within the store root. File contents are synced before
// publication, but directory entries are not synced; survival after power loss
// is therefore not guaranteed. Abrupt termination can leave temporary files.
type ObjectStore struct {
	root string
}

// NewObjectStore creates a store rooted at root. It does not create directories
// until the first Put.
func NewObjectStore(root string) *ObjectStore {
	return &ObjectStore{root: root}
}

// Put streams r into a temporary file and publishes it without replacing an
// existing object. It returns the lowercase hexadecimal SHA-256 identifier.
// If an object already exists at that identifier, Put verifies its integrity
// and returns ErrIntegrity if it is not a regular file or its content differs.
// A cleanup failure is returned along with any earlier error. An object may
// already have been published when a cleanup error is returned.
func (s *ObjectStore) Put(r io.Reader) (id string, resultErr error) {
	if err := os.MkdirAll(s.root, 0755); err != nil {
		return "", fmt.Errorf("create store root: %w", err)
	}
	f, err := os.CreateTemp(s.root, ".object-*")
	if err != nil {
		return "", fmt.Errorf("create temporary object: %w", err)
	}
	defer func() {
		if err := os.Remove(f.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove temporary object: %w", err))
		}
	}()
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), r); err != nil {
		return "", fmt.Errorf("write object: %w", err)
	}
	if err := f.Sync(); err != nil {
		return "", fmt.Errorf("sync object: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("close object: %w", err)
	}

	id = hex.EncodeToString(h.Sum(nil))
	path := s.objectPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return "", fmt.Errorf("create object directory: %w", err)
	}
	if err := os.Link(f.Name(), path); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("publish object: %w", err)
		}
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return "", fmt.Errorf("inspect existing object: %w", statErr)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%w: %s is not a regular file", ErrIntegrity, id)
		}
		if err := s.Verify(id); err != nil {
			return "", fmt.Errorf("verify existing object: %w", err)
		}
	}
	return id, nil
}

func validObjectID(id string) bool {
	if len(id) != sha256.Size*2 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (s *ObjectStore) objectPath(id string) string {
	return filepath.Join(s.root, "objects", id[:2], id)
}

// Get opens an object without verifying its content. The caller must close the
// returned reader. Invalid identifiers and missing objects return
// ErrInvalidObjectID and ErrObjectNotFound, respectively.
func (s *ObjectStore) Get(id string) (io.ReadCloser, error) {
	if !validObjectID(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidObjectID, id)
	}
	f, err := os.Open(s.objectPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrObjectNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("open object: %w", err)
	}
	return f, nil
}

// Verify streams the object and returns ErrIntegrity if its contents do not
// match its identifier. It returns the same identifier and lookup errors as Get.
func (s *ObjectStore) Verify(id string) error {
	r, err := s.Get(id)
	if err != nil {
		return err
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return fmt.Errorf("read object for verification: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != id {
		return fmt.Errorf("%w: %s", ErrIntegrity, id)
	}
	return nil
}
