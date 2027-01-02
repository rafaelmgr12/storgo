//go:build linux || darwin

package identity

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func newPaired(t *testing.T) (root string, p *Paired) {
	t.Helper()
	root = t.TempDir()
	p = openPaired(t, root)
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	return root, p
}

func lockStopped(t *testing.T, root string) *Stopped {
	t.Helper()
	s, err := LockStopped(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestStoppedNeedsPairedNode(t *testing.T) {
	open := t.TempDir()
	if _, err := Load(open); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"open": open, "new": t.TempDir(), "missing": filepath.Join(t.TempDir(), "none")} {
		if s, err := LockStopped(root); !errors.Is(err, ErrOpenMode) {
			if err == nil {
				s.Close()
			}
			t.Errorf("%s node: %v, want %v", name, err, ErrOpenMode)
		}
		if _, err := os.Lstat(filepath.Join(root, "lock")); err == nil {
			t.Errorf("%s node got a lock file", name)
		}
	}

	root, running := newPaired(t)
	if s, err := LockStopped(root); err == nil {
		s.Close()
		t.Error("locked the directory of a running node")
	}
	running.Close()
	lockStopped(t, root)
	if p, err := OpenPaired(root); err == nil {
		p.Close()
		t.Error("started a node during an offline command")
	}
}

func TestResetReplacesIdentity(t *testing.T) {
	plain := func(root string) error { return os.WriteFile(nodeIDPath(root), []byte(newID()+"\n"), 0600) }
	damage := func(root string) error { return os.Truncate(keyPath(root), 100) }
	for name, prepare := range map[string]func(root string) error{
		"paired":                 func(string) error { return nil },
		"damaged key":            damage,
		"no key":                 func(root string) error { return os.Remove(keyPath(root)) },
		"no credentials":         func(root string) error { return os.RemoveAll(CredentialsDir(root)) },
		"no node ID":             func(root string) error { return os.Remove(nodeIDPath(root)) },
		"unfinished, bad key":    func(root string) error { return errors.Join(plain(root), damage(root)) },
		"interrupted in between": plain, // The new key is stored, but not the marker.
	} {
		t.Run(name, func(t *testing.T) {
			root, old := newPaired(t)
			old.Close()
			if err := prepare(root); err != nil {
				t.Fatal(err)
			}
			s := lockStopped(t, root)
			if err := s.Reset(); err != nil {
				t.Fatal(err)
			}
			s.Close()
			if _, err := Load(root); !errors.Is(err, errPaired) {
				t.Errorf("Load after Reset = %v, want %v", err, errPaired)
			}
			if p := openPaired(t, root); p.NodeID == old.NodeID || p.Key.Equal(old.Key) {
				t.Error("the node kept its old identity")
			}
		})
	}
}

func TestLeaveIsTheOnlyWayToOpenMode(t *testing.T) {
	root, old := newPaired(t)
	old.Close()
	wantClosed := func(when string) {
		t.Helper()
		if id, err := Load(root); err == nil {
			t.Errorf("%s: started in open mode as %s", when, id)
		}
	}
	s := lockStopped(t, root)
	if err := s.Leave(); err == nil {
		t.Error("left with a key in place")
	}
	wantClosed("with a key")
	if err := os.Remove(nodeIDPath(root)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.DeleteCredentials(); err != nil {
			t.Fatal(err)
		}
		wantClosed("without credentials")
	}
	if p, err := OpenPaired(root); err == nil {
		p.Close()
		t.Error("started in paired mode without a key")
	}
	s.Close()

	s = lockStopped(t, root) // Repeat after an interruption.
	if err := errors.Join(s.DeleteCredentials(), s.Leave()); err != nil {
		t.Fatal(err)
	}
	if id, err := Load(root); err != nil || id == old.NodeID {
		t.Errorf("Load = %q, %v, want a new node ID", id, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"lock", "node-id"}) {
		t.Errorf("files = %v, want only the lock and the node ID", names)
	}
}
