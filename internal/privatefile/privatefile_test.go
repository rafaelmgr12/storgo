//go:build unix

package privatefile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteReplacesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	for _, want := range []string{"first", "second", ""} {
		if err := Write(path, []byte(want)); err != nil {
			t.Fatal(err)
		}
		if got, err := Read(path, 6); err != nil || string(got) != want {
			t.Fatalf("Read = %q, %v, want %q", got, err, want)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("mode = %v, %v, want 0600", info.Mode(), err)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("directory = %v, %v, want one file", entries, err)
	}
}

func TestReadRefusesUnsafeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := Write(path, []byte("content")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, 6); !errors.Is(err, errTooLarge) {
		t.Errorf("Read above the limit = %v, want %v", err, errTooLarge)
	}
	link := path + "-link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []fs.FileMode{0640, 0620, 0604} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{path, link} {
			if _, err := Read(p, 7); !errors.Is(err, errMode) {
				t.Errorf("Read with mode %v = %v, want %v", mode, err, errMode)
			}
		}
	}
}

func TestMkdirAllRefusesSharedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "secrets")
	for range 2 {
		if err := MkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(link); err == nil {
		t.Error("MkdirAll accepted a symlink")
	}
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(dir); !errors.Is(err, errMode) {
		t.Errorf("MkdirAll = %v, want %v", err, errMode)
	}
}

func TestFailedWriteLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	// A rename cannot replace a directory that has content.
	if err := os.MkdirAll(filepath.Join(path, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, nil); err == nil {
		t.Fatal("Write over a directory succeeded")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("directory = %v, %v, want no temporary file", entries, err)
	}
}

func TestReadDoesNotWaitForNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, 1); !errors.Is(err, errKind) {
		t.Errorf("Read = %v, want %v", err, errKind)
	}
}

func TestFileOfAnotherUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing the owner needs root")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := Write(path, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, 1); err == nil {
		t.Error("Read accepted the file of another user")
	}
	if err := os.Chown(dir, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, nil); err == nil {
		t.Error("Write used the directory of another user")
	}
}
