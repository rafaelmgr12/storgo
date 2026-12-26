package folder

import (
	"errors"
	"os"
	"path/filepath"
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
