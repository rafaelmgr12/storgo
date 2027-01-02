//go:build unix

package privatefile

import (
	"io/fs"
	"syscall"
)

// owner returns the user ID that owns a file, or false if it is unknown.
func owner(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
