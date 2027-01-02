package pairing

import (
	"errors"
	"path/filepath"
	"testing"
)

func (d *DB) state(t *testing.T) string {
	t.Helper()
	all, err := d.Devices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		return ""
	}
	return all[0].State()
}

func TestDeviceStates(t *testing.T) {
	d := newTest(t)
	key := newID()
	added, err := d.addPending(t.Context(), key, newID(), newID())
	if err != nil {
		t.Fatal(err)
	}
	pair := func(pairingID string) func() error {
		return func() error { return d.MarkPaired(t.Context(), pairingID) }
	}
	revoke := func(id string) func() error {
		return func() error { _, err := d.Revoke(t.Context(), id); return err }
	}
	for _, step := range []struct {
		name   string
		change func() error
		err    error
		state  string
	}{
		{"pair another", pair(newID()), ErrNoDevice, StatePending},
		{"pair", pair(added.PairingID), nil, StatePaired},
		{"pair again", pair(added.PairingID), nil, StatePaired},
		{"revoke another", revoke(DeviceID(newID())), ErrNoDevice, StatePaired},
		{"revoke the full fingerprint", revoke(key), ErrNoDevice, StatePaired},
		{"revoke", revoke(DeviceID(key)), nil, StateRevoked},
		{"revoke again", revoke(DeviceID(key)), nil, StateRevoked},
		{"pair after revoking", pair(added.PairingID), ErrNoDevice, StateRevoked},
	} {
		if err := step.change(); !errors.Is(err, step.err) {
			t.Errorf("%s = %v, want %v", step.name, err, step.err)
		}
		if got := d.state(t); got != step.state {
			t.Errorf("state after %s = %s, want %s", step.name, got, step.state)
		}
	}
}

func TestPairingAgainKeepsHistory(t *testing.T) {
	path, self, key := filepath.Join(t.TempDir(), "pairing.db"), newID(), newID()
	d := openTest(t, path, self)
	first, err := d.addPending(t.Context(), key, newID(), newID())
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint, err := d.Revoke(t.Context(), DeviceID(key)); err != nil || fingerprint != key {
		t.Fatalf("Revoke of a pending device = %q, %v, want %q", fingerprint, err, key)
	}
	d.Close()
	d = openTest(t, path, self)
	if d.state(t) != StateRevoked {
		t.Fatal("the revocation was lost")
	}
	second, err := d.addPending(t.Context(), key, newID(), newID())
	if err != nil || second.PairingID == first.PairingID {
		t.Fatalf("pairing again = %+v, %v, want a new pairing ID", second, err)
	}
	all, err := d.Devices(t.Context())
	if err != nil || len(all) != 2 || all[0] != second || all[1].State() != StateRevoked {
		t.Errorf("Devices = %+v, %v, want the current one before the revoked one", all, err)
	}
}
