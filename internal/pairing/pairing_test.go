package pairing

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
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

func testID(c string) string { return strings.Repeat(c, 64) }

func TestDatabaseBelongsToOneKey(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "pairing.db"), testID("a")
	openTest(t, path, key).Close()
	if d, err := Open(t.Context(), path, testID("b")); !errors.Is(err, ErrOtherKey) {
		if err == nil {
			d.Close()
		}
		t.Errorf("Open with another key = %v, want %v", err, ErrOtherKey)
	}

	d := openTest(t, path, key)
	if _, err := d.db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err := Open(t.Context(), path, key); err == nil {
		d.Close()
		t.Error("opened a newer schema")
	}
}

func TestSchemaAllowsOneCurrentDevice(t *testing.T) {
	d := openTest(t, filepath.Join(t.TempDir(), "pairing.db"), testID("a"))
	add := func(pairingID string) error {
		_, err := d.db.Exec("INSERT INTO devices (pairing_id, fingerprint, node_id, folder_id, created_at) VALUES (?, ?, ?, ?, 1)",
			testID(pairingID), testID("b"), testID("c"), testID("d"))
		return err
	}
	set := func(query string) {
		t.Helper()
		if _, err := d.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := add("1"); err != nil {
		t.Fatal(err)
	}
	if err := add("2"); err == nil {
		t.Error("added a second device while one is pending")
	}
	set("UPDATE devices SET paired_at = 2")
	if err := add("2"); err == nil {
		t.Error("added a second device while one is paired")
	}
	set("UPDATE devices SET revoked_at = 3")
	if err := add("2"); err != nil {
		t.Errorf("add a device after revoking the first: %v", err)
	}
	set("UPDATE devices SET revoked_at = 3") // Revoked devices may share a time.
}
