//go:build linux || darwin

package identity

import (
	"io/fs"
	"os"
	"os/exec"
	"testing"
)

func newKey(t *testing.T, root string) (nodeID, fingerprint string) {
	t.Helper()
	if err := os.Mkdir(CredentialsDir(root), 0700); err != nil {
		t.Fatal(err)
	}
	nodeID = newID()
	key, err := createKey(root, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err = Fingerprint(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return nodeID, fingerprint
}

func TestKeyPersistsAndIsUnique(t *testing.T) {
	root := t.TempDir()
	wantID, want := newKey(t, root)
	id, key, err := readKey(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Fingerprint(key.Public())
	if err != nil || id != wantID || got != want || !validID(got) {
		t.Errorf("readKey = %q, %q, %v, want %q, %q", id, got, err, wantID, want)
	}
	if _, other := newKey(t, t.TempDir()); other == want {
		t.Error("two nodes have the same key")
	}
}

func TestDamagedKeyIsRefused(t *testing.T) {
	for name, change := range map[string]func(path string) error{
		"truncated":     func(p string) error { return os.Truncate(p, 100) },
		"empty":         func(p string) error { return os.Truncate(p, 0) },
		"other version": func(p string) error { return os.WriteFile(p, []byte(`{"version":2}`), 0600) },
		"no key":        func(p string) error { return os.WriteFile(p, []byte(`{"version":1,"node_id":"`+newID()+`"}`), 0600) },
		"readable":      func(p string) error { return os.Chmod(p, fs.FileMode(0644)) },
	} {
		root := t.TempDir()
		newKey(t, root)
		if err := change(keyPath(root)); err != nil {
			t.Fatal(err)
		}
		if _, key, err := readKey(root); err == nil || key != nil {
			t.Errorf("%s: readKey succeeded", name)
		}
	}
}

func TestLockCoversOtherProcesses(t *testing.T) {
	if root := os.Getenv("STORGO_TEST_LOCK"); root != "" {
		if f, err := lock(root); err == nil {
			f.Close()
			t.Fatal("locked twice")
		}
		return
	}
	root := t.TempDir()
	f, err := lock(root)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLockCoversOtherProcesses$")
	cmd.Env = append(os.Environ(), "STORGO_TEST_LOCK="+root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("second process: %v\n%s", err, out)
	}
	f.Close()
	if f, err = lock(root); err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	f.Close()
}
