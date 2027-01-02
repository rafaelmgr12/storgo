package pairing

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/rafaelmgr12/storgo/internal/pairing/pairingdb"
)

// States of a device on the source. Only StatePaired can give access.
const (
	StatePending = "pending"
	StatePaired  = "paired"
	StateRevoked = "revoked"
	StateJoining = "joining" // Only on the destination, until the source answers.
)

var (
	// ErrDevicePresent means that the current device must be revoked first.
	ErrDevicePresent = errors.New("a device is already paired")
	// ErrNoDevice means that no approved device matches.
	ErrNoDevice = errors.New("unknown device")
)

// Device is one approval: a key may read a folder under a pairing ID. A device
// that pairs again gets a new one.
type Device struct {
	PairingID, Fingerprint, NodeID, FolderID string
	CreatedAt                                time.Time
	PairedAt, RevokedAt                      time.Time // Zero until they happen.
}

// DeviceID shortens a key fingerprint for people.
func DeviceID(fingerprint string) string { return fingerprint[:min(16, len(fingerprint))] }

// State returns one of the State constants.
func (d Device) State() string {
	switch {
	case !d.RevokedAt.IsZero():
		return StateRevoked
	case !d.PairedAt.IsZero():
		return StatePaired
	default:
		return StatePending
	}
}

func deviceOf(row pairingdb.Device) Device {
	at := func(seconds int64) time.Time {
		if seconds == 0 {
			return time.Time{}
		}
		return time.Unix(seconds, 0)
	}
	return Device{
		PairingID: row.PairingID, Fingerprint: row.Fingerprint, NodeID: row.NodeID, FolderID: row.FolderID,
		CreatedAt: at(row.CreatedAt), PairedAt: at(row.PairedAt), RevokedAt: at(row.RevokedAt),
	}
}

// Devices lists every approval. The current one comes first.
func (d *DB) Devices(ctx context.Context) ([]Device, error) {
	rows, err := d.queries.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	devices := make([]Device, len(rows))
	for i, row := range rows {
		devices[i] = deviceOf(row)
	}
	return devices, nil
}

// Current returns the pending or paired device, or ErrNoDevice.
func (d *DB) Current(ctx context.Context) (Device, error) { return current(ctx, d.queries) }

func current(ctx context.Context, q *pairingdb.Queries) (Device, error) {
	row, err := q.GetCurrentDevice(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNoDevice
	}
	if err != nil {
		return Device{}, err
	}
	return deviceOf(row), nil
}

// addPending approves a key for a folder. The device gets no access yet.
func (d *DB) addPending(ctx context.Context, fingerprint, nodeID, folderID string) (Device, error) {
	var added Device
	err := d.update(ctx, func(q *pairingdb.Queries) error {
		if _, err := current(ctx, q); !errors.Is(err, ErrNoDevice) {
			return errors.Join(err, ErrDevicePresent)
		}
		if err := q.AddDevice(ctx, pairingdb.AddDeviceParams{
			PairingID: newID(), Fingerprint: fingerprint, NodeID: nodeID, FolderID: folderID, CreatedAt: d.now().Unix(),
		}); err != nil {
			return err
		}
		var err error
		added, err = current(ctx, q)
		return err
	})
	return added, err
}

// MarkPaired gives access to a pending device. Call it only after the receipts
// belong to its pairing ID. Repeating it changes nothing. It returns
// ErrNoDevice if the device was revoked meanwhile.
func (d *DB) MarkPaired(ctx context.Context, pairingID string) error {
	return d.update(ctx, func(q *pairingdb.Queries) error {
		device, err := current(ctx, q)
		if err != nil {
			return err
		}
		if device.PairingID != pairingID {
			return ErrNoDevice
		}
		_, err = q.MarkPaired(ctx, pairingdb.MarkPairedParams{PairingID: pairingID, PairedAt: d.now().Unix()})
		return err
	})
}

// newID returns 32 random bytes in hexadecimal.
func newID() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // It never fails since Go 1.24.
	return hex.EncodeToString(b[:])
}
