//go:build !unix

package privatefile

import "io/fs"

// owner cannot tell here, so every private file is refused.
func owner(fs.FileInfo) (int, bool) { return 0, false }
