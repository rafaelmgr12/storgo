// Package apitoken keeps the secret of the HTTP API in a private file.
package apitoken

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const size = 32

var errInvalid = errors.New("invalid API token file")

// Read returns the token at path. It refuses a file that other users can
// access or that belongs to someone else than the current user or root.
func Read(path string) (string, error) {
	// Opening a named pipe without O_NONBLOCK would wait for a writer.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("open API token: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("check API token: %w", err)
	}
	if err := checkPrivate(info); err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(f, 2*size+2))
	if err != nil {
		return "", fmt.Errorf("read API token: %w", err)
	}
	token := strings.TrimSuffix(string(b), "\n")
	if raw, err := hex.DecodeString(token); err != nil || len(raw) != size {
		return "", errInvalid // The cause could quote the content.
	}
	return token, nil
}

func checkPrivate(info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errInvalid
	}
	if info.Mode().Perm()&0077 != 0 {
		return errors.New("other users can access the API token file")
	}
	if uid, ok := owner(info); !ok || uid != 0 && uid != os.Geteuid() {
		return errors.New("the API token file belongs to another user")
	}
	return nil
}

// Rotate replaces the token at path with a new one, creating the file if it is
// missing. Readers see either the old token or the new one.
func Rotate(path string) error {
	if err := rotate(path); err != nil {
		return fmt.Errorf("rotate API token: %w", err)
	}
	return nil
}

func rotate(path string) error {
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	// A file created by another user, even root, could be unreadable to the node.
	if uid, ok := owner(info); !ok || uid != os.Geteuid() {
		return errors.New("run as the owner of its directory")
	}
	temp, err := writeToken(dir)
	if err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		return errors.Join(err, os.Remove(temp))
	}
	return syncDir(dir)
}

// writeToken stores a new token under a temporary name that it returns.
func writeToken(dir string) (string, error) {
	var raw [size]byte
	_, _ = rand.Read(raw[:])                     // It never fails since Go 1.24.
	f, err := os.CreateTemp(dir, ".api-token-*") // Mode 0600.
	if err != nil {
		return "", err
	}
	_, err = io.WriteString(f, hex.EncodeToString(raw[:])+"\n")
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
