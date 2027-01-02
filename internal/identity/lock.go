//go:build linux || darwin

package identity

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lock takes the exclusive lock on root without waiting. Closing the file
// releases it, and so does the end of the process. The file stays, because
// deleting it would let two processes lock different files.
func lock(root string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(root, "lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		err = errors.New("another process uses the data directory")
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}
