package folder

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxPathBytes = 1024
	maxNameBytes = 255

	// stateDir holds Storgo's own files inside a synced folder.
	stateDir = ".storgo"
	// These mark the names of files that B keeps beside a destination.
	conflictMark = ".storgo-conflict-"
	localMark    = ".storgo-local-"
)

// validPath reports whether p can name a synced file. It accepts slash-separated
// UTF-8 relative to the folder and rejects names reserved by Storgo. It does not
// detect symlinks, so open the path through os.Root as well.
func validPath(p string) bool {
	if len(p) > maxPathBytes || !utf8.ValidString(p) || strings.ContainsRune(p, '\\') ||
		strings.ContainsFunc(p, unicode.IsControl) {
		return false
	}
	for name := range strings.SplitSeq(p, "/") {
		if name == "" || name == "." || name == ".." || len(name) > maxNameBytes || reservedName(name) {
			return false
		}
	}
	return true
}

// reservedName ignores case and invisible characters. Filesystems on macOS can
// treat names that differ only in those as the same file, which would let a
// peer reach stateDir under another spelling.
func reservedName(name string) bool {
	name = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		// Upper case first, so that letters such as U+017F also fold to ASCII.
		return unicode.ToLower(unicode.ToUpper(r))
	}, name)
	return name == stateDir || strings.Contains(name, conflictMark) || strings.Contains(name, localMark)
}

// ignoredName reports whether name belongs to a file that an operating system
// or an editor creates on its own. It takes one name, not a path.
func ignoredName(name string) bool {
	for _, pattern := range []string{".DS_Store", "._*", "~$*", ".~lock.*#", ".*.swp"} {
		if ok, err := path.Match(pattern, name); err == nil && ok {
			return true
		}
	}
	return false
}
