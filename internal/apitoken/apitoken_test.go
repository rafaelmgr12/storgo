//go:build unix

package apitoken

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRotateReplacesToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api-token")
	if _, err := Read(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read without a file = %v, want %v", err, fs.ErrNotExist)
	}
	seen := make(map[string]bool)
	for range 3 {
		if err := Rotate(path); err != nil {
			t.Fatal(err)
		}
		token, err := Read(path)
		if err != nil || len(token) != 64 || seen[token] {
			t.Fatalf("Read = %d characters, %v, want a new token of 64", len(token), err)
		}
		seen[token] = true
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("mode = %v, %v, want 0600", info.Mode(), err)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("directory = %v, %v, want only the token", entries, err)
	}
}

func TestFailedRotationKeepsToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "api-token")
	// A rename cannot replace a directory that has content.
	if err := os.MkdirAll(filepath.Join(path, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := Rotate(path); err == nil {
		t.Fatal("Rotate over a directory succeeded")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("directory = %v, %v, want no temporary file", entries, err)
	}
}

func TestReadRefusesUnsafeFile(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	for name, tt := range map[string]struct {
		content string
		mode    fs.FileMode
	}{
		"group":   {valid, 0640},
		"others":  {valid, 0604},
		"empty":   {"", 0600},
		"short":   {valid[1:], 0600},
		"long":    {valid + "a", 0600},
		"not hex": {strings.Repeat("xy", 32), 0600},
		"spaces":  {" " + valid, 0600},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "api-token")
			if err := os.WriteFile(path, []byte(tt.content), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tt.mode); err != nil {
				t.Fatal(err)
			}
			link := path + "-link"
			if err := os.Symlink(path, link); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{path, link} {
				token, err := Read(p)
				if err == nil || token != "" {
					t.Fatalf("Read = %q, want an error", token)
				}
				if tt.content != "" && strings.Contains(err.Error(), tt.content) {
					t.Errorf("error quotes the file: %v", err)
				}
			}
		})
	}
}

func TestReadDoesNotWaitForNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api-token")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); !errors.Is(err, errInvalid) {
		t.Errorf("Read = %v, want %v", err, errInvalid)
	}
}

func TestTokenOfAnotherUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing the owner needs root")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "api-token")
	if err := Rotate(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Error("Read accepted the file of another user")
	}
	if err := os.Chown(dir, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if err := Rotate(path); err == nil {
		t.Error("Rotate wrote to the directory of another user")
	}
}
