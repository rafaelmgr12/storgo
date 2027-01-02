//go:build linux || darwin

package node

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/pairing"
)

func (n *Node) wantDevice(t *testing.T, want ...Device) {
	t.Helper()
	got, err := n.Devices(t.Context())
	same := slices.EqualFunc(got.Devices, want, func(a, b Device) bool { return a.ID == b.ID && a.State == b.State })
	if err != nil || !same {
		t.Errorf("devices = %+v, %v, want %+v", got, err, want)
	}
}

func TestSuspendedDevice(t *testing.T) {
	r := newPairedRoot(t)
	opts := Options{Paired: true, SyncSource: r.dir}
	id := pairing.DeviceID(deviceKey)
	n := startNode(t, r.root, opts)
	n.wantDevice(t, Device{ID: id, State: pairing.StatePaired})
	n.Close()
	if err := os.Remove(filepath.Join(r.root, "folder.db")); err != nil {
		t.Fatal(err)
	}
	n = startNode(t, r.root, opts)
	n.wantDevice(t, Device{ID: id, State: StateSuspended})
	if _, err := n.Invite(t.Context(), ""); !errors.Is(err, pairing.ErrDevicePresent) {
		t.Errorf("Invite = %v, want %v", err, pairing.ErrDevicePresent)
	}
}

func TestPairingRoles(t *testing.T) {
	open := startNode(t, t.TempDir(), Options{})
	source := startNode(t, t.TempDir(), Options{Paired: true, SyncSource: t.TempDir()})
	dest := startNode(t, t.TempDir(), Options{Paired: true, SyncDest: t.TempDir()})
	idle := startNode(t, t.TempDir(), Options{Paired: true})
	invite := func(n *Node) error { _, err := n.Invite(t.Context(), ""); return err }
	join := func(n *Node) error { _, err := n.Join(t.Context(), "x"); return err }
	address := func(n *Node) error { return n.SetSourceAddress(t.Context(), "a:1") }
	revoke := func(n *Node) error { return n.Revoke(t.Context(), "x") }
	for _, tt := range []struct {
		name                     string
		call                     func(*Node) error
		onSource, onDest, onIdle error
	}{
		{"invite", invite, nil, ErrPairingRole, ErrPairingRole},
		{"join", join, ErrPairingRole, pairing.ErrCode, ErrPairingRole},
		{"address", address, ErrPairingRole, pairing.ErrNotJoined, ErrPairingRole},
		{"revoke", revoke, pairing.ErrNoDevice, pairing.ErrNoDevice, ErrPairingRole},
	} {
		for n, want := range map[*Node]error{open: ErrOpenMode, source: tt.onSource, dest: tt.onDest, idle: tt.onIdle} {
			if err := tt.call(n); !errors.Is(err, want) {
				t.Errorf("%s = %v, want %v", tt.name, err, want)
			}
		}
	}
}
