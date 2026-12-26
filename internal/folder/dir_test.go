package folder

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOpenDirRefusesSymlinkInsideRoot(t *testing.T) {
	path := t.TempDir()
	if err := os.MkdirAll(filepath.Join(path, "a", "b"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(path, "link")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for dir, want := range map[string]error{".": nil, "a/b": nil, "link": errNotDirectory, "link/b": errNotDirectory, "c": os.ErrNotExist} {
		got, err := openDir(root, dir)
		if !errors.Is(err, want) {
			t.Errorf("openDir(%q) error = %v, want %v", dir, err, want)
		}
		if err == nil {
			got.Close()
		}
	}
}

func TestOpenRegularRefusesOtherFiles(t *testing.T) {
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(path, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(path, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, want := range map[string]error{"file": nil, "link": errNotRegular, "dir": errNotRegular, "pipe": errNotRegular, "none": os.ErrNotExist} {
		f, _, err := openRegular(root, name)
		if !errors.Is(err, want) {
			t.Errorf("openRegular(%q) error = %v, want %v", name, err, want)
		}
		if err == nil {
			f.Close()
		}
	}
}
