//go:build !linux && !darwin

package identity

import (
	"errors"
	"os"
)

func lock(string) (*os.File, error) {
	return nil, errors.New("paired mode is not available on this system")
}
