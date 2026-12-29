// Package privatefile reads and writes small files that hold secrets.
package privatefile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

var (
	errKind     = errors.New("not a regular file")
	errMode     = errors.New("other users can access it")
	errOwner    = errors.New("it belongs to another user")
	errTooLarge = errors.New("file too large")
)

// Read returns the content of the file at path, up to limit bytes. It refuses
// a file that other users can access or that belongs to someone else than the
// current user or root.
func Read(path string, limit int64) ([]byte, error) {
	// Opening a named pipe without O_NONBLOCK would wait for a writer.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errKind
	}
	if err := checkAccess(info); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errTooLarge
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func checkAccess(info fs.FileInfo) error {
	if info.Mode().Perm()&0077 != 0 {
		return errMode
	}
	if uid, ok := owner(info); !ok || uid != 0 && uid != os.Geteuid() {
		return errOwner
	}
	return nil
}

// MkdirAll creates the directory at path for the current user only. It refuses
// an existing one that other users can access.
func MkdirAll(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("not a directory")
	}
	return errors.Join(checkAccess(info), syncDir(filepath.Dir(path)))
}

// Write replaces the file at path, creating it if it is missing. Readers see
// either the old content or the new one, also after a crash.
func Write(path string, b []byte) error {
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	// A file created by another user, even root, could be unreadable to the node.
	if uid, ok := owner(info); !ok || uid != os.Geteuid() {
		return errors.New("run as the owner of its directory")
	}
	temp, err := writeTemp(dir, b)
	if err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		return errors.Join(err, os.Remove(temp))
	}
	return syncDir(dir)
}

func writeTemp(dir string, b []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".private-*") // Mode 0600.
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(f.Name()))
	}
	return f.Name(), nil
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
