package pairing

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

func TestOnlyCurrentAttemptChangesSource(t *testing.T) {
	d := newTest(t)
	start := func(address string) JoinAttempt {
		t.Helper()
		a, err := d.StartJoin(t.Context(), testCode(address))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	want := func(when string, a *JoinAttempt, nodeID string) {
		t.Helper()
		r, err := d.Remote(t.Context())
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if joining := r.Attempt != nil; joining != (a != nil) || joining && r.Attempt.ID != a.ID || r.NodeID != nodeID {
			t.Errorf("%s: source = %+v, want attempt %+v and node %q", when, r, a, nodeID)
		}
	}
	late := func(when string, attemptID string) {
		t.Helper()
		if ok, err := d.FinishJoin(t.Context(), attemptID, newID()); ok || err != nil {
			t.Errorf("%s: FinishJoin = %v, %v, want no effect", when, ok, err)
		}
		if ok, err := d.DropJoin(t.Context(), attemptID); ok || err != nil {
			t.Errorf("%s: DropJoin = %v, %v, want no effect", when, ok, err)
		}
	}

	first, second := start("one:1"), start("two:2")
	late("replaced", first.ID)
	want("replaced", &second, "")
	if r, err := d.Remote(t.Context()); err != nil || r.Address != "two:2" || !bytes.Equal(r.Attempt.Secret, second.Secret) {
		t.Errorf("source = %+v, %v, want the second code", r, err)
	}

	if ok, err := d.DropJoin(t.Context(), second.ID); !ok || err != nil {
		t.Fatalf("DropJoin = %v, %v", ok, err)
	}
	late("refused", second.ID)
	third := start("three:3")
	if err := d.Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	late("canceled", third.ID)
	if _, err := d.Remote(t.Context()); !errors.Is(err, ErrNotJoined) {
		t.Errorf("Remote after canceling = %v, want %v", err, ErrNotJoined)
	}

	fourth, nodeID := start("four:4"), newID()
	if ok, err := d.FinishJoin(t.Context(), fourth.ID, nodeID); !ok || err != nil {
		t.Fatalf("FinishJoin = %v, %v", ok, err)
	}
	late("finished", fourth.ID)
	want("paired", nil, nodeID)
	if _, err := d.StartJoin(t.Context(), testCode("five:5")); !errors.Is(err, ErrJoined) {
		t.Errorf("StartJoin while paired = %v, want %v", err, ErrJoined)
	}
	var secret []byte
	if err := d.db.QueryRow("SELECT secret FROM remote").Scan(&secret); err != nil || len(secret) != 0 {
		t.Errorf("stored secret = %x, %v, want none", secret, err)
	}
}

func TestAddressChangesWithoutPairingAgain(t *testing.T) {
	d := newTest(t)
	if err := d.SetAddress(t.Context(), "new:1"); !errors.Is(err, ErrNotJoined) {
		t.Errorf("SetAddress without a source = %v, want %v", err, ErrNotJoined)
	}
	if err := d.Forget(t.Context()); !errors.Is(err, ErrNotJoined) {
		t.Errorf("Forget without a source = %v, want %v", err, ErrNotJoined)
	}
	a, err := d.StartJoin(t.Context(), testCode("old:1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetAddress(t.Context(), "new:1"); err != nil {
		t.Fatal(err)
	}
	if r, err := d.Remote(t.Context()); err != nil || r.Address != "new:1" || r.Attempt.ID != a.ID || r.Fingerprint != a.Fingerprint {
		t.Errorf("source = %+v, %v, want only another address", r, err)
	}
}

func TestResetEndsPairingsAndAdoptsNewKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pairing.db")
	d := openTest(t, path, newID())
	if _, err := d.addPending(t.Context(), newID(), newID(), newID()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartJoin(t.Context(), testCode("a:1")); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for range 2 {
		if err := Reset(t.Context(), path); err != nil {
			t.Fatal(err)
		}
	}
	d = openTest(t, path, newID())
	if _, err := d.Remote(t.Context()); !errors.Is(err, ErrNotJoined) || d.state(t) != StateRevoked {
		t.Errorf("after Reset: source %v, device %q, want neither", err, d.state(t))
	}
	if err := Reset(t.Context(), filepath.Join(t.TempDir(), "new.db")); err != nil {
		t.Errorf("Reset without a database: %v", err)
	}
}
