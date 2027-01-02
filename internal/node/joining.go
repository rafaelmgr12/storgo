package node

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/node/pull"
	"github.com/rafaelmgr12/storgo/internal/pairing"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
)

// destPairing follows the one source that this node trusts.
type destPairing struct {
	db    *pairing.DB
	creds *peerconn.Credentials
	peer  peer.Peer
	log   *slog.Logger

	mu sync.Mutex // Keeps Revoke from removing a source that it did not check.
}

// source returns where to read the folder right now. It implements the
// argument of pull.Folder.
func (d *destPairing) source(ctx context.Context) (pull.Source, error) {
	r, err := d.db.Remote(ctx)
	if errors.Is(err, pairing.ErrNotJoined) || err == nil && r.Attempt != nil {
		return pull.Source{}, peer.ErrNotPaired
	}
	if err != nil {
		return pull.Source{}, err
	}
	return pull.Source{Addr: r.Address, NodeID: r.NodeID, Peer: d.peer.WithDial(peerconn.DialTLS(d.creds, r.Fingerprint))}, nil
}

// Join saves a code, uses it once and returns the new state. Without an
// answer, run keeps trying. A refused code returns peer.ErrPairingRefused.
func (d *destPairing) Join(ctx context.Context, code pairing.Code) (string, error) {
	d.mu.Lock()
	attempt, err := d.db.StartJoin(ctx, code)
	d.mu.Unlock()
	if err != nil {
		return "", err
	}
	if err := d.try(ctx, attempt); errors.Is(err, peer.ErrPairingRefused) {
		return "", err
	}
	r, err := d.db.Remote(ctx)
	if err != nil {
		return "", err
	}
	if r.Attempt != nil {
		return pairing.StateJoining, nil
	}
	return pairing.StatePaired, nil
}

// try sends one request. Its answer has no effect if the attempt was replaced
// or canceled meanwhile.
func (d *destPairing) try(ctx context.Context, a pairing.JoinAttempt) error {
	nodeID, err := d.peer.WithDial(peerconn.DialTLS(d.creds, a.Fingerprint)).RequestPairing(ctx, a.Address, a.Secret)
	refused := errors.Is(err, peer.ErrPairingRefused)
	if err != nil && !refused {
		return err
	}
	// The source has decided, so record it even if the caller is gone.
	local := context.WithoutCancel(ctx)
	if refused {
		if dropped, dropErr := d.db.DropJoin(local, a.ID); dropErr != nil {
			return dropErr
		} else if dropped {
			d.log.Warn("pairing_refused")
		}
		return err
	}
	finished, err := d.db.FinishJoin(local, a.ID, nodeID)
	if finished {
		d.log.Info("pairing_accepted")
	}
	return err
}

// run repeats an attempt without an answer, at once and then at each tick,
// until ctx is canceled.
func (d *destPairing) run(ctx context.Context, tick <-chan time.Time) {
	for ctx.Err() == nil {
		if r, err := d.db.Remote(ctx); err == nil && r.Attempt != nil {
			_ = d.try(ctx, *r.Attempt) // The state shows that it is still joining.
		}
		select {
		case <-ctx.Done():
		case <-tick:
		}
	}
}

// Revoke forgets the source with the given short ID or cancels its attempt.
// The source keeps its own record until someone revokes this node there.
func (d *destPairing) Revoke(ctx context.Context, deviceID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, err := d.db.Remote(ctx)
	if errors.Is(err, pairing.ErrNotJoined) || err == nil && pairing.DeviceID(r.Fingerprint) != deviceID {
		return pairing.ErrNoDevice
	}
	if err == nil {
		err = d.db.Forget(ctx)
	}
	if err == nil {
		d.log.Info("pairing_revoked")
	}
	return err
}
