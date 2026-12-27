//go:build !unix

package folder

import "io/fs"

// hasOtherName cannot tell here, so recovery keeps the file.
func hasOtherName(fs.FileInfo) bool { return false }
