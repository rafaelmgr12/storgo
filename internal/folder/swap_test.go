package folder

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

const (
	staged = "staging/new"
	dest   = "docs/report"
)

// swapRoot holds a staged file and an older destination in separate directories.
func swapRoot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	for _, dir := range []string{"staging", "docs"} {
		if err := root.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, root, staged, "new")
	write(t, root, dest, "old")
	return root
}

func write(t *testing.T, root *os.Root, name, content string) {
	t.Helper()
	if err := root.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func wantContent(t *testing.T, root *os.Root, name, want string) {
	t.Helper()
	got, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("content of %s = %q, want %q", name, got, want)
	}
}

func TestSwapExchangesFilesInDifferentDirectories(t *testing.T) {
	root := swapRoot(t)
	if err := swap(root, staged, dest); err != nil {
		t.Fatal(err)
	}
	wantContent(t, root, dest, "new")
	wantContent(t, root, staged, "old")
}

// An editor can keep the old file open and save after the swap.
func TestSwapKeepsLateWriteThroughOpenFile(t *testing.T) {
	root := swapRoot(t)
	editor, err := root.OpenFile(dest, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()

	if err := swap(root, staged, dest); err != nil {
		t.Fatal(err)
	}
	const local = "docs/report.storgo-local"
	if err := root.Link(staged, local); err != nil {
		t.Fatal(err)
	}
	if err := root.Remove(staged); err != nil {
		t.Fatal(err)
	}
	if _, err := editor.WriteString(" edited late"); err != nil {
		t.Fatal(err)
	}
	wantContent(t, root, dest, "new")
	wantContent(t, root, local, "old edited late")
}

func TestSwapLeavesStagedFileWhenDestinationIsMissing(t *testing.T) {
	root := swapRoot(t)
	if err := root.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if err := swap(root, staged, dest); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("swap error = %v, want %v", err, fs.ErrNotExist)
	}
	wantContent(t, root, staged, "new")
	if _, err := root.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat(%q) error = %v, want %v", dest, err, fs.ErrNotExist)
	}
}

// The destination can become a directory just before the swap. Its contents
// must survive, and a second swap must put it back.
func TestSwapPreservesDirectory(t *testing.T) {
	root := swapRoot(t)
	if err := root.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, root, dest+"/inside", "kept")

	if err := swap(root, staged, dest); err != nil {
		t.Fatal(err)
	}
	wantContent(t, root, dest, "new")
	wantContent(t, root, staged+"/inside", "kept")

	if err := swap(root, staged, dest); err != nil {
		t.Fatal(err)
	}
	wantContent(t, root, staged, "new")
	wantContent(t, root, dest+"/inside", "kept")
}

func TestSwapRejectsParentOutsideRoot(t *testing.T) {
	root := swapRoot(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "report")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(outside, "link"); err != nil {
		t.Fatal(err)
	}
	if err := swap(root, staged, "link/report"); err == nil {
		t.Error("swap through an escaping symlink succeeded")
	}
	wantContent(t, root, staged, "new")
	if got, err := os.ReadFile(target); err != nil || string(got) != "outside" {
		t.Errorf("outside file = %q, %v, want %q", got, err, "outside")
	}
}

func TestSwapErrorIdentifiesMissingSupport(t *testing.T) {
	tests := []struct {
		err         error
		unsupported bool
	}{
		{syscall.EINVAL, true},
		{syscall.ENOSYS, true},
		{syscall.ENOTSUP, true},
		{syscall.EOPNOTSUPP, true},
		{syscall.ENOENT, false},
		{syscall.EACCES, false},
	}
	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			err := swapError(tt.err)
			if got := errors.Is(err, errSwapUnsupported); got != tt.unsupported {
				t.Errorf("errors.Is(%v, errSwapUnsupported) = %v, want %v", err, got, tt.unsupported)
			}
			if !errors.Is(err, tt.err) {
				t.Errorf("swapError(%v) = %v, want the cause preserved", tt.err, err)
			}
		})
	}
}
