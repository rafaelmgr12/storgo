//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

func TestVerifiedDiskWriteFailure(t *testing.T) {
	// Limit file sizes in the child only. No other test shares this process.
	root := os.Getenv("STORGO_TEST_WRITE_ROOT")
	if root == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestVerifiedDiskWriteFailure$")
		cmd.Env = append(os.Environ(), "STORGO_TEST_WRITE_ROOT="+t.TempDir())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	var original syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &original); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	limit := original
	limit.Cur = 4
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &original); err != nil {
			t.Error(err)
		}
	}()
	const data = "larger than four bytes"
	s := NewObjectStore(root)
	if err := s.PutVerified(digest(data), int64(len(data)), strings.NewReader(data)); !errors.Is(err, syscall.EFBIG) {
		t.Fatalf("expected file size error, got %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected files after failed write: %v, %v", entries, err)
	}
}
