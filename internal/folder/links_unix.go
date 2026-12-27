//go:build unix

package folder

import (
	"io/fs"
	"syscall"
)

// hasOtherName reports whether another hard link keeps the bytes of a file
// after this name is removed.
func hasOtherName(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}
