package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/node"
)

// TestPeerIDCompatibility builds the caller from this checkout and starts
// the peer from a separate binary. Run from both revisions to test both
// directions without adding a PeerID command to the daemon.
func TestPeerIDCompatibility(t *testing.T) {
	bin := os.Getenv("STORGO_PEER_BIN")
	if bin == "" {
		t.Skip("set STORGO_PEER_BIN to the other revision's storgod binary")
	}
	remote := startBinary(t, bin, t.TempDir())
	local, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id, err := local.PeerID(ctx, remote.peer)
	if err != nil {
		t.Fatal(err)
	}
	if id != remote.id {
		t.Fatalf("PeerID = %q, want running daemon's ID %q", id, remote.id)
	}
}
