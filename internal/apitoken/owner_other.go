//go:build !unix

package apitoken

import "io/fs"

// owner cannot tell here, so every token file is refused.
func owner(fs.FileInfo) (int, bool) { return 0, false }
