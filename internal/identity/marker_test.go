//go:build linux || darwin

package identity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openPaired(t *testing.T, root string) *Paired {
	t.Helper()
	p, err := OpenPaired(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func TestStartupTable(t *testing.T) {
	const (
		missing = "missing"
		plain   = "plain"
		marked  = "marker"
		valid   = "valid"
		other   = "other ID"
		invalid = "invalid"
	)
	for _, tt := range []struct {
		nodeID, key          string
		wantOpen, wantPaired string // Part of the error, or empty.
	}{
		{plain, missing, "", ""},
		{plain, valid, "", ""},
		{plain, other, "", "another node ID"},
		{plain, invalid, "", "reset-identity"},
		{marked, valid, "leave-paired-mode", ""},
		{marked, missing, "leave-paired-mode", "reset-identity"},
		{marked, invalid, "leave-paired-mode", "reset-identity"},
		{missing, valid, "node-id is missing", ""},
		{missing, invalid, "node-id is missing", "reset-identity"},
		{missing, missing, "", ""},
		{invalid, valid, "invalid node identity", "invalid node identity"},
	} {
		t.Run(tt.nodeID+"/"+tt.key, func(t *testing.T) {
			for _, mode := range []string{"open", "paired"} {
				root := t.TempDir()
				id, err := Load(root)
				if err != nil {
					t.Fatal(err)
				}
				if tt.key != missing {
					p := openPaired(t, root)
					p.Close()
				}
				path := filepath.Join(root, "node-id")
				switch tt.nodeID {
				case marked:
					err = os.WriteFile(path, []byte(marker+"\n"), 0600)
				case invalid:
					err = os.WriteFile(path, []byte("damaged"), 0600)
				case missing:
					err = os.Remove(path)
				}
				if err == nil && tt.key == invalid {
					err = os.Truncate(keyPath(root), 100)
				}
				if err == nil && tt.key == other {
					id = newID()
					err = os.WriteFile(path, []byte(id+"\n"), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}

				want, got := tt.wantOpen, ""
				if mode == "open" {
					got, err = Load(root)
				} else {
					want = tt.wantPaired
					var p *Paired
					if p, err = OpenPaired(root); err == nil {
						got = p.NodeID
						p.Close()
					}
				}
				if want != "" {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("%s mode: error = %v, want %q", mode, err, want)
					}
					continue
				}
				isNew := tt.nodeID == missing && tt.key == missing
				if err != nil || !validID(got) || (got == id) == isNew {
					t.Errorf("%s mode: ID = %q, %v, want %q or a new one %v", mode, got, err, id, isNew)
				}
			}
		})
	}
}

func TestEnteringPairedModeCanStopAnywhere(t *testing.T) {
	root := t.TempDir()
	id, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	p := openPaired(t, root)
	key := p.Key
	p.Close()

	// Before Commit the node still works in open mode.
	if got, err := Load(root); err != nil || got != id {
		t.Fatalf("Load before Commit = %q, %v, want %q", got, err, id)
	}
	for range 2 {
		p = openPaired(t, root)
		if p.NodeID != id || !p.Key.Equal(key) {
			t.Fatal("the node changed its ID or key")
		}
		if err := p.Commit(); err != nil {
			t.Fatal(err)
		}
		p.Close()
		if _, err := Load(root); err == nil {
			t.Fatal("a paired node started in open mode")
		}
	}
}

func TestSharedCredentialsAreRefused(t *testing.T) {
	root := t.TempDir()
	openPaired(t, root).Close()
	if err := os.Chmod(CredentialsDir(root), 0755); err != nil {
		t.Fatal(err)
	}
	if p, err := OpenPaired(root); err == nil {
		p.Close()
		t.Error("OpenPaired accepted a directory readable by other users")
	}
}
