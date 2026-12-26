package folder

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

var (
	errNotDirectory = errors.New("not a directory")
	errNotRegular   = errors.New("not a regular file")
)

// openDir opens a slash-separated directory below root and refuses a symlink in
// any component. os.Root alone follows links that stay inside it. The caller
// closes the result.
func openDir(root *os.Root, dir string) (*os.Root, error) {
	current, err := root.OpenRoot(".")
	if err != nil || dir == "." {
		return current, err
	}
	for name := range strings.SplitSeq(dir, "/") {
		next, err := openChild(current, name)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func openChild(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("open %s: %w", name, errNotDirectory)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// The name can become a symlink between both calls.
	opened, err := child.Stat(".")
	if err == nil && !os.SameFile(info, opened) {
		err = fmt.Errorf("open %s: %w", name, errNotDirectory)
	}
	if err != nil {
		child.Close()
		return nil, err
	}
	return child, nil
}

// openRegular opens name in parent for reading without following a symlink.
// O_NONBLOCK avoids waiting forever if the name has just become a named pipe.
func openRegular(parent *os.Root, name string) (*os.File, fs.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("open %s: %w", name, errNotRegular)
	}
	f, err := parent.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err == nil && !os.SameFile(info, opened) {
		err = fmt.Errorf("open %s: %w", name, errNotRegular)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, opened, nil
}

// syncDir persists the names in dir.
func syncDir(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
