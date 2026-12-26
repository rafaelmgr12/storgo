package folder

import (
	"errors"
	"syscall"
)

var (
	errObject    = errors.New("object does not match its entry")
	errNameTaken = errors.New("name already in use")
	errBusy      = errors.New("destination keeps changing")
	errLongName  = errors.New("name too long")
)

func reasonOf(err error) string {
	is := func(targets ...error) bool {
		for _, target := range targets {
			if errors.Is(err, target) {
				return true
			}
		}
		return false
	}
	switch {
	case is(errObject):
		return reasonObject
	case is(errNameTaken):
		return reasonNameTaken
	case is(errBusy):
		return reasonBusy
	case is(errSwapUnsupported, syscall.EXDEV):
		return reasonNoSwap
	case is(syscall.ENOSPC, syscall.EDQUOT):
		return reasonDiskFull
	case is(syscall.EACCES, syscall.EPERM, syscall.EROFS):
		return reasonPermission
	case is(errNotDirectory, errNotRegular, errLongName, syscall.ENOTDIR, syscall.EISDIR,
		syscall.ENAMETOOLONG, syscall.ELOOP, syscall.EILSEQ):
		return reasonPath
	default:
		return reasonIO
	}
}
