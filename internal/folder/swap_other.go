//go:build !linux && !darwin

package folder

import "syscall"

func exchange(int, string, int, string) error { return syscall.ENOSYS }
