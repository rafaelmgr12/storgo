//go:build linux || darwin

package node

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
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

func syncStatus(t *testing.T, n *Node) folder.Status {
	t.Helper()
	st, err := n.SyncStatus(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Device == nil {
		t.Fatal("the status has no device field")
	}
	return st
}

func TestPairAndDeliverFile(t *testing.T) {
	rootA, rootB, dirA, dirB := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	name := "private-name.txt"
	if err := os.WriteFile(filepath.Join(dirA, name), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	var logs logBuffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	optsA := Options{Paired: true, SyncSource: dirA, Logger: logger}
	optsB := Options{Paired: true, SyncDest: dirB, Logger: logger}
	a, b := startNode(t, rootA, optsA), startNode(t, rootB, optsB)
	cycle := func() { // A new node starts a cycle at once.
		t.Helper()
		b.Close()
		b = startNode(t, rootB, optsB)
		eventually(t, "a cycle", func() bool { st := syncStatus(t, b); return st.LastError != "" || st.ScannedAt != nil })
	}
	eventually(t, "the first scan", func() bool { return syncStatus(t, a).ScannedAt != nil })
	cycle()
	if st := syncStatus(t, b); st.LastError != "not_paired" || *st.Device != "" {
		t.Errorf("status before pairing = %+v, want not_paired", st)
	}
	a.wantDevice(t)
	b.wantDevice(t)

	invitation, err := a.Invite(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	joined, err := b.Join(t.Context(), invitation.Code)
	if err != nil || joined.State != pairing.StatePaired || joined.SourceID != invitation.DeviceID {
		t.Fatalf("Join = %+v, %v, want the device %s", joined, err, invitation.DeviceID)
	}
	idA, idB := invitation.DeviceID, joined.DeviceID
	a.wantDevice(t, Device{ID: idB, State: pairing.StatePaired})
	b.wantDevice(t, Device{ID: idA, State: pairing.StatePaired})

	cycle()
	if got, err := os.ReadFile(filepath.Join(dirB, name)); err != nil || string(got) != "content" {
		t.Errorf("delivered file = %q, %v, want the content", got, err)
	}
	if st := syncStatus(t, a); !st.AllSaved || *st.Device != idB {
		t.Errorf("status of A = %+v, want everything saved on %s", st, idB)
	}
	if st := syncStatus(t, b); !st.AllSaved || *st.Device != idA {
		t.Errorf("status of B = %+v, want everything saved from %s", st, idA)
	}

	// A restart keeps the pairing and the receipts. Only the address changes.
	a.Close()
	a = startNode(t, rootA, optsA)
	eventually(t, "a scan after the restart", func() bool { return syncStatus(t, a).AllSaved })
	if err := b.SetSourceAddress(t.Context(), a.Addr()); err != nil {
		t.Fatal(err)
	}
	cycle()
	if st := syncStatus(t, b); st.LastError != "" {
		t.Errorf("status of B at the new address = %+v, want no error", st)
	}

	// A revocation that stopped after its first step keeps the receipts.
	if _, err := a.paired.db.Revoke(t.Context(), idB); err != nil {
		t.Fatal(err)
	}
	if st := syncStatus(t, a); st.AllSaved || st.Counts["saved"] != 1 {
		t.Errorf("status during the revocation = %+v, want a saved file but not everything saved", st)
	}
	if err := a.Revoke(t.Context(), idB); err != nil {
		t.Fatal(err)
	}
	a.wantDevice(t, Device{ID: idB, State: pairing.StateRevoked})
	if st := syncStatus(t, a); st.AllSaved || *st.Device != "" || st.Counts["waiting"] != 1 {
		t.Errorf("status after the revocation = %+v, want one waiting file", st)
	}
	cycle()
	if st := syncStatus(t, b); st.LastError != "not_paired" {
		t.Errorf("status of the revoked device = %+v, want not_paired", st)
	}
	if err := b.Revoke(t.Context(), idA); err != nil {
		t.Fatal(err)
	}
	b.wantDevice(t)

	code, err := pairing.ParseCode(invitation.Code)
	if err != nil {
		t.Fatal(err)
	}
	code.Address = a.Addr()
	used, err := code.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Join(t.Context(), used); !errors.Is(err, peer.ErrPairingRefused) {
		t.Errorf("used code = %v, want %v", err, peer.ErrPairingRefused)
	}
	text := logs.String()
	for _, want := range []string{"pairing_invited", "pairing_accepted", "pairing_revoked", "pairing_refused"} {
		if !strings.Contains(text, want) {
			t.Errorf("logs lack %s", want)
		}
	}
	for _, secret := range []string{invitation.Code, idA, idB, a.ID, b.ID, name, dirA, dirB, a.Addr(), b.Addr()} {
		if strings.Contains(text, secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
}

func TestEmptyFolderIsNotSavedWithoutDevice(t *testing.T) {
	a := startNode(t, t.TempDir(), Options{Paired: true, SyncSource: t.TempDir()})
	eventually(t, "the first scan", func() bool { return syncStatus(t, a).ScannedAt != nil })
	if st := syncStatus(t, a); st.AllSaved {
		t.Errorf("status = %+v, want nothing saved", st)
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
	if st := syncStatus(t, n); *st.Device != "" {
		t.Errorf("status names the suspended device %s", *st.Device)
	}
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
	if st, err := open.SyncStatus(t.Context(), ""); !errors.Is(err, ErrNoFolder) || st.Device != nil {
		t.Errorf("status in open mode = %+v, %v, want no device field", st, err)
	}
}
