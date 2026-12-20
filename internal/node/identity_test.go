package node

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestIdentityPersistsAndIsUnique(t *testing.T) {
	root := t.TempDir()
	a, err := LoadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadIdentity(root)
	if err != nil || a != b {
		t.Fatalf("identity changed: %q %v", b, err)
	}
	c, err := LoadIdentity(t.TempDir())
	if err != nil || a == c {
		t.Fatalf("different root: %q %v", c, err)
	}
}

func TestIdentityConcurrentInitialization(t *testing.T) {
	root := t.TempDir()
	const n = 16
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) { defer wg.Done(); ids[i], errs[i] = LoadIdentity(root) }(i)
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil || ids[i] != ids[0] {
			t.Fatalf("identity %d: %q %v", i, ids[i], errs[i])
		}
	}
}

func TestIdentityRejectsCorruptFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "node-id"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root); err == nil {
		t.Fatal("expected error")
	}
}
