package pairing

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T, path, fingerprint string) *DB {
	t.Helper()
	d, err := Open(t.Context(), path, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func newTest(t *testing.T) *DB {
	t.Helper()
	d := openTest(t, filepath.Join(t.TempDir(), "pairing.db"), newID())
	clock := time.Unix(1000, 0)
	d.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	return d
}

func TestDatabaseBelongsToOneKey(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "pairing.db"), newID()
	d := openTest(t, path, key)
	added, err := d.addPending(t.Context(), newID(), newID(), newID())
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	d = openTest(t, path, key)
	if got, err := d.Current(t.Context()); err != nil || got != added {
		t.Errorf("Current after reopening = %+v, %v, want %+v", got, err, added)
	}
	if _, err := d.db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err := Open(t.Context(), path, key); err == nil {
		d.Close()
		t.Error("opened a newer schema")
	}
}

func TestDatabaseRefusesAnotherKey(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "pairing.db"), newID()
	openTest(t, path, key).Close()
	if d, err := Open(t.Context(), path, newID()); !errors.Is(err, ErrOtherKey) {
		if err == nil {
			d.Close()
		}
		t.Errorf("Open with another key = %v, want %v", err, ErrOtherKey)
	}
	openTest(t, path, key)
}

func TestOnlyOneCurrentDevice(t *testing.T) {
	d := newTest(t)
	if _, err := d.Current(t.Context()); !errors.Is(err, ErrNoDevice) {
		t.Errorf("Current of a new database = %v, want %v", err, ErrNoDevice)
	}
	if _, err := d.addPending(t.Context(), newID(), newID(), newID()); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{StatePending, StatePaired} {
		if _, err := d.addPending(t.Context(), newID(), newID(), newID()); !errors.Is(err, ErrDevicePresent) {
			t.Errorf("second device while %s = %v, want %v", state, err, ErrDevicePresent)
		}
		// The index also refuses a second row without the check above.
		if _, err := d.db.Exec("INSERT INTO devices VALUES (?, ?, ?, ?, 1, 0, 0)", newID(), newID(), newID(), newID()); err == nil {
			t.Errorf("the schema allows a second device while %s", state)
		}
		if _, err := d.db.Exec("UPDATE devices SET paired_at = 2"); err != nil {
			t.Fatal(err)
		}
	}
}
