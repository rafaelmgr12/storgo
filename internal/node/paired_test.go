//go:build linux || darwin

package node

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/pairing"
)

func startPairedNode(t *testing.T, root string, opts Options) (*Node, error) {
	t.Helper()
	opts.Paired, opts.Logger = true, slog.New(slog.DiscardHandler)
	n, err := NewWithOptions(t.Context(), root, "127.0.0.1:0", opts)
	if err == nil {
		t.Cleanup(func() { n.Close() })
	}
	return n, err
}

func TestPairedStartupOrder(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	for _, tt := range []struct {
		name    string
		prepare func(root string) error
		want    string // Part of the first error. The address is always taken.
		entered bool
	}{
		{"everything else works", func(string) error { return nil }, "address already in use", true},
		{"readable token", func(root string) error { return os.Chmod(TokenPath(root), 0644) }, "API token", false},
		{"readable credentials", func(root string) error { return os.Chmod(identity.CredentialsDir(root), 0755) }, "credentials directory", false},
		{"another key", func(root string) error {
			return os.Remove(filepath.Join(identity.CredentialsDir(root), "identity.json"))
		}, "another node key", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			opts := Options{SyncSource: t.TempDir(), Paired: true, Logger: slog.New(slog.DiscardHandler)}
			n, err := startPairedNode(t, root, opts)
			if err != nil {
				t.Fatal(err)
			}
			if err := n.Close(); err != nil {
				t.Fatal(err)
			}
			// Go back to just before the marker.
			if err := errors.Join(os.WriteFile(filepath.Join(root, "node-id"), []byte(n.ID+"\n"), 0600), tt.prepare(root)); err != nil {
				t.Fatal(err)
			}

			if n, err := NewWithOptions(t.Context(), root, busy.Addr().String(), opts); err == nil || !strings.Contains(err.Error(), tt.want) {
				if err == nil {
					n.Close()
				}
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if _, err := identity.Load(root); (err != nil) != tt.entered {
				t.Errorf("Load after the failure = %v, want paired mode %v", err, tt.entered)
			}
			s, err := identity.LockStopped(root)
			if err != nil {
				t.Fatalf("the failed start kept the lock: %v", err)
			}
			s.Close()
		})
	}
}

func TestInterruptedPairingFinishesBeforeListening(t *testing.T) {
	r := newPairedRoot(t)
	s := r.open(r.fingerprint)
	s.receipts = &failingReceipts{s.source, errors.New("disk full")}
	if err := s.Revoke(t.Context(), pairing.DeviceID(deviceKey)); err == nil {
		t.Fatal("the revocation finished")
	}
	s.receipts = s.source
	s.step = func(point string) {
		if point == "admitted" {
			s.receipts = &failingReceipts{s.source, errors.New("disk full")}
		}
	}
	if err := s.pair(deviceKey); err == nil {
		t.Fatal("the pairing finished")
	}
	s.close()

	if n, err := NewWithOptions(t.Context(), r.root, "127.0.0.1:x", Options{SyncSource: r.dir, Paired: true, Logger: slog.New(slog.DiscardHandler)}); err == nil {
		n.Close()
		t.Fatal("listened on an invalid port")
	}
	if got := r.open(r.fingerprint).state(); got != "paired with receipts revoked" {
		t.Errorf("state when the listener opens = %q, want the pairing finished", got)
	}
}

func TestPairedModeRejectsConflictingOptions(t *testing.T) {
	dir, id := t.TempDir(), strings.Repeat("a", 64)
	root := t.TempDir()
	for name, opts := range map[string]Options{
		"two roles":       {SyncSource: dir, SyncDest: t.TempDir()},
		"sync_to_id":      {SyncSource: dir, SyncToID: id},
		"sync_from":       {SyncDest: dir, SyncFrom: "a:1"},
		"sync_from_id":    {SyncDest: dir, SyncFromID: id},
		"pull_from":       {PullFrom: "a:1"},
		"pull_id":         {PullID: id},
		"publish_catalog": {PublishCatalog: true},
	} {
		if _, err := startPairedNode(t, root, opts); err == nil {
			t.Errorf("started with %s", name)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Errorf("rejected options left %v, %v", entries, err)
	}
	if _, err := startPairedNode(t, root, Options{SyncSource: root}); err == nil {
		t.Error("started with the data directory as the folder")
	}
}

func TestOpenModeStaysAsItWas(t *testing.T) {
	root := t.TempDir()
	n := startNode(t, root, Options{SyncSource: t.TempDir(), SyncToID: deviceID})
	if n.paired != nil {
		t.Error("an open node has the state of paired mode")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !slices.Contains([]string{"node-id", "folder.db", "folder.db-journal", "storage"}, e.Name()) {
			t.Errorf("open mode created %s", e.Name())
		}
	}
}

func TestPairedNodeSendsNothingInPlain(t *testing.T) {
	other := startNode(t, t.TempDir(), Options{})
	n, err := startPairedNode(t, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := n.PeerID(t.Context(), other.Addr()); err == nil {
		t.Errorf("a paired node got the ID %s over a plain connection", id)
	}
	if id, err := other.PeerID(t.Context(), n.Addr()); err == nil {
		t.Errorf("an open node got the ID %s of a paired node", id)
	}
}
