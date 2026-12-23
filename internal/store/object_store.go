package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidObjectSize = errors.New("invalid object size")
	ErrInvalidObjectID   = errors.New("invalid object ID")
	ErrObjectNotFound    = errors.New("object not found")
	ErrIntegrity         = errors.New("object integrity check failed")
)

// ObjectStore stores immutable objects addressed by the SHA-256 of their bytes.
// Publication uses hard links, requiring a filesystem that supports atomic hard
// link creation and directory syncing. Support depends on the operating system
// and filesystem. Abrupt termination can leave temporary files; even successful
// sync calls cannot guarantee the behavior of faulty hardware or filesystems.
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
func (s *ObjectStore) Put(r io.Reader) (string, error) {
	return s.publish(r, nil, syncDirectories)
}

type expectation struct {
	id   string
	size int64
}

// PutVerified consumes exactly size bytes from src without closing it.
// Only a matching digest may be published. As with Put, a late sync or
// cleanup failure may leave a complete object visible.
func (s *ObjectStore) PutVerified(id string, size int64, src io.Reader) error {
	if !ValidObjectID(id) {
		return fmt.Errorf("%w: %q", ErrInvalidObjectID, id)
	}
	if size < 0 {
		return ErrInvalidObjectSize
	}
	_, err := s.publish(src, &expectation{id, size}, syncDirectories)
	return err
}

func (s *ObjectStore) publish(r io.Reader, want *expectation, syncDirs func(string) error) (id string, resultErr error) {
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
	closed := false
	defer func() {
		if !closed {
			if err := f.Close(); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("close temporary object: %w", err))
			}
		}
	}()

	h := sha256.New()
	if want != nil {
		r = io.LimitReader(r, want.size)
	}
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err != nil {
		return "", fmt.Errorf("write object: %w", err)
	}
	id = hex.EncodeToString(h.Sum(nil))
	if want != nil {
		if n != want.size {
			return "", fmt.Errorf("receive object: %w", io.ErrUnexpectedEOF)
		}
		if id != want.id {
			return "", fmt.Errorf("%w: incoming digest mismatch", ErrIntegrity)
		}
	}
	if err := f.Sync(); err != nil {
		return "", fmt.Errorf("sync object: %w", err)
	}
	closed = true
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("close object: %w", err)
	}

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
	if err := syncDirs(filepath.Dir(path)); err != nil {
		return "", fmt.Errorf("sync object directories: %w", err)
	}
	return id, nil
}

// syncDirectories persists directory entries bottom-up, including newly created
// store ancestors. Some platforms or filesystems do not support directory Sync.
func syncDirectories(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for {
		f, err := os.Open(dir)
		if err != nil {
			return err
		}
		syncErr := f.Sync()
		closeErr := f.Close()
		if err := errors.Join(syncErr, closeErr); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

// Cleanup removes abandoned temporary objects. The caller must ensure no Put
// or PutVerified operations are active in any process using this root while cleanup runs.
func (s *ObjectStore) Cleanup() error {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read store root: %w", err)
	}
	var result error
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".object-") && entry.Type().IsRegular() {
			if err := os.Remove(filepath.Join(s.root, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				result = errors.Join(result, fmt.Errorf("remove %s: %w", entry.Name(), err))
			}
		}
	}
	return result
}

// ValidObjectID reports whether id is a canonical lowercase SHA-256 digest.
func ValidObjectID(id string) bool {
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
	f, err := s.open(id)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (s *ObjectStore) open(id string) (*os.File, error) {
	if !ValidObjectID(id) {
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
	_, err = verifyBytes(r, id)
	return err
}

func verifyBytes(r io.Reader, id string) (int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return 0, fmt.Errorf("read object for verification: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != id {
		return 0, fmt.Errorf("%w: %s", ErrIntegrity, id)
	}
	return n, nil
}

// OpenVerified verifies and rewinds a single file handle. The caller owns
// the returned reader. A different file at the same path cannot redirect it.
func (s *ObjectStore) OpenVerified(id string) (body io.ReadCloser, size int64, err error) {
	f, err := s.open(id)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		if err != nil {
			if closeErr := f.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, fmt.Errorf("stat object: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%w: non-regular object %s", ErrIntegrity, id)
	}
	n, err := verifyBytes(f, id)
	if err != nil {
		return nil, 0, err
	}
	if n != info.Size() {
		return nil, 0, fmt.Errorf("%w: object size changed", ErrIntegrity)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, fmt.Errorf("rewind object: %w", err)
	}
	return f, n, nil
}
