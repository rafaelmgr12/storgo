package pairing

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafaelmgr12/storgo/internal/pairing/pairingdb"
)

var (
	// ErrJoined means that the destination must forget its source first.
	ErrJoined = errors.New("already paired with a source")
	// ErrNotJoined means that the destination has no source.
	ErrNotJoined = errors.New("not paired with a source")
)

// JoinAttempt is one use of a code on the destination. Only the current one
// can change the state, so a late reply to another one has no effect.
type JoinAttempt struct {
	ID          string // Random. It never leaves this node.
	Address     string
	Fingerprint string
	Secret      []byte
	CreatedAt   time.Time
}

// Remote is the source that a destination trusts. It is joining while Attempt
// is set.
type Remote struct {
	Address, Fingerprint, NodeID string
	Attempt                      *JoinAttempt
}

// Remote returns the current source, or ErrNotJoined.
func (d *DB) Remote(ctx context.Context) (Remote, error) {
	row, err := d.queries.GetRemote(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Remote{}, ErrNotJoined
	}
	if err != nil {
		return Remote{}, err
	}
	r := Remote{Address: row.Address, Fingerprint: row.Fingerprint, NodeID: row.NodeID}
	if row.State != StatePaired {
		r.Attempt = &JoinAttempt{ID: row.AttemptID, Address: row.Address, Fingerprint: row.Fingerprint,
			Secret: row.Secret, CreatedAt: time.Unix(row.CreatedAt, 0)}
	}
	return r, nil
}

// StartJoin saves a new attempt and replaces an unfinished one. It returns
// ErrJoined if the node already has a source.
func (d *DB) StartJoin(ctx context.Context, c Code) (JoinAttempt, error) {
	a := JoinAttempt{ID: newID(), Address: c.Address, Fingerprint: c.Fingerprint, Secret: c.Secret, CreatedAt: d.now()}
	n, err := d.queries.SetAttempt(ctx, pairingdb.SetAttemptParams{
		AttemptID: a.ID, Address: a.Address, Fingerprint: a.Fingerprint, Secret: a.Secret, CreatedAt: a.CreatedAt.Unix(),
	})
	if err != nil {
		return JoinAttempt{}, err
	}
	if n == 0 {
		return JoinAttempt{}, ErrJoined
	}
	return a, nil
}

// FinishJoin pairs with the node that accepted an attempt and forgets the
// secret. It reports false if the attempt is not the current one.
func (d *DB) FinishJoin(ctx context.Context, attemptID, nodeID string) (bool, error) {
	n, err := d.queries.FinishAttempt(ctx, pairingdb.FinishAttemptParams{AttemptID: attemptID, NodeID: nodeID})
	return n > 0, err
}

// DropJoin forgets a refused attempt. It reports false if the attempt is not
// the current one.
func (d *DB) DropJoin(ctx context.Context, attemptID string) (bool, error) {
	n, err := d.queries.DropAttempt(ctx, attemptID)
	return n > 0, err
}

// SetAddress changes where the source is. Its key stays the same.
func (d *DB) SetAddress(ctx context.Context, address string) error {
	return wantRow(d.queries.SetAddress(ctx, address))
}

// Forget removes the source or cancels the attempt. The source keeps its own
// record until someone revokes this device there.
func (d *DB) Forget(ctx context.Context) error { return wantRow(d.queries.DeleteRemote(ctx)) }

func wantRow(n int64, err error) error {
	if err == nil && n == 0 {
		return ErrNotJoined
	}
	return err
}
