package pairing

import (
	"context"
	"errors"

	"github.com/rafaelmgr12/storgo/internal/pairing/pairingdb"
)

// Revoke ends the access of the device with the given short ID and returns its
// fingerprint. Repeating it changes nothing.
func (d *DB) Revoke(ctx context.Context, deviceID string) (string, error) {
	var fingerprint string
	err := d.update(ctx, func(q *pairingdb.Queries) error {
		rows, err := q.ListDevices(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows { // The current one comes first.
			if DeviceID(row.Fingerprint) != deviceID {
				continue
			}
			fingerprint = row.Fingerprint
			if row.RevokedAt == 0 {
				_, err = q.RevokeCurrent(ctx, d.now().Unix())
			}
			return err
		}
		return ErrNoDevice
	})
	return fingerprint, err
}

// Reset ends every pairing in the database at path and lets it adopt another
// key. It creates the database if it is missing.
func Reset(ctx context.Context, path string) error {
	d, err := open(ctx, path)
	if err != nil {
		return err
	}
	err = d.update(ctx, func(q *pairingdb.Queries) error {
		if _, err := q.RevokeCurrent(ctx, d.now().Unix()); err != nil {
			return err
		}
		if _, err := q.DeleteRemote(ctx); err != nil {
			return err
		}
		return q.SetSelf(ctx, "")
	})
	return errors.Join(err, d.Close())
}
