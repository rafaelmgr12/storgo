// Package folder copies one folder to another node in one direction.
package folder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// errSwapUnsupported means that the system or the filesystem cannot exchange
// two names atomically. Neither name has changed.
var errSwapUnsupported = errors.New("atomic swap not supported")

// swap atomically exchanges the entries at a and b, which must both exist on
// one filesystem. Names are relative to root, and their parent directories
// cannot escape it. Symlinks in the last component are exchanged, not followed.
//
// Another program can change either entry just before the exchange, even into
// a directory. The caller must inspect what it received before removing it.
func swap(root *os.Root, a, b string) error {
	dirA, err := root.Open(filepath.Dir(a))
	if err != nil {
		return fmt.Errorf("open parent directory: %w", err)
	}
	defer dirA.Close()
	dirB, err := root.Open(filepath.Dir(b))
	if err != nil {
		return fmt.Errorf("open parent directory: %w", err)
	}
	defer dirB.Close()

	err = exchange(int(dirA.Fd()), filepath.Base(a), int(dirB.Fd()), filepath.Base(b))
	return swapError(err)
}

func swapError(err error) error {
	switch {
	case err == nil:
		return nil
	// Linux filesystems reject the unknown flag with EINVAL.
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENOSYS),
		errors.Is(err, syscall.ENOTSUP), errors.Is(err, syscall.EOPNOTSUPP):
		return fmt.Errorf("%w: %w", errSwapUnsupported, err)
	default:
		return fmt.Errorf("swap files: %w", err)
	}
}
