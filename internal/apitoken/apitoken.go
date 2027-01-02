// Package apitoken keeps the secret of the HTTP API in a private file.
package apitoken

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/privatefile"
)

const size = 32

// Read returns the token at path. It refuses a file that is not private.
func Read(path string) (string, error) {
	b, err := privatefile.Read(path, 2*size+1)
	if err != nil {
		return "", fmt.Errorf("read API token: %w", err)
	}
	token := strings.TrimSuffix(string(b), "\n")
	if raw, err := hex.DecodeString(token); err != nil || len(raw) != size {
		return "", errors.New("invalid API token file") // The cause could quote the content.
	}
	return token, nil
}

// Rotate replaces the token at path with a new one, creating the file if it is
// missing. Readers see either the old token or the new one.
func Rotate(path string) error {
	var raw [size]byte
	_, _ = rand.Read(raw[:]) // It never fails since Go 1.24.
	if err := privatefile.Write(path, []byte(hex.EncodeToString(raw[:])+"\n")); err != nil {
		return fmt.Errorf("rotate API token: %w", err)
	}
	return nil
}
