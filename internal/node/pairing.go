package node

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/pairing"
)

// ConnectionCloser ends every open connection of one key.
type ConnectionCloser interface{ CloseKey(fingerprint string) }

// receiptBook is the part of folder.db that a pairing changes.
type receiptBook interface {
	Binding(ctx context.Context) (folderID, receiptsFrom string, err error)
	AcceptReceiptsFrom(ctx context.Context, sender string) error
}

// sourcePairing decides which device may read the folder of this node.
//
// pairing.db and folder.db cannot commit together. A device therefore has
// access only while both name the same pairing and folder. Each change first
// cuts access or gives it last, and reconcile finishes one that stopped
// halfway.
type sourcePairing struct {
	fingerprint string // Key of this node.
	db          *pairing.DB
	inviter     *pairing.Inviter
	receipts    receiptBook
	conns       ConnectionCloser
	log         *slog.Logger
	step        func(point string) // Runs where a crash leaves another state.

	mu      sync.Mutex // Serializes acceptance and revocation.
	ignored int        // Wrong codes without an answer since the last log.
}

var errNoAccess = errors.New("no access")

// Authorize implements peer.Authorizer.
func (s *sourcePairing) Authorize(ctx context.Context, fingerprint string) (peer.Authorization, error) {
	device, err := s.access(ctx)
	if err != nil {
		return peer.Authorization{}, err
	}
	if device.Fingerprint != fingerprint {
		return peer.Authorization{}, errNoAccess
	}
	return peer.Authorization{PairingID: device.PairingID, NodeID: device.NodeID, FolderID: device.FolderID}, nil
}

// access returns the device on which both databases agree.
func (s *sourcePairing) access(ctx context.Context) (pairing.Device, error) {
	device, err := s.db.Current(ctx)
	if err != nil {
		return pairing.Device{}, err
	}
	folderID, from, err := s.receipts.Binding(ctx)
	if err != nil {
		return pairing.Device{}, err
	}
	if device.State() != pairing.StatePaired || device.FolderID != folderID || device.PairingID != from {
		return pairing.Device{}, errNoAccess
	}
	return device, nil
}

// Invite opens an invite to the current folder. It returns
// pairing.ErrDevicePresent until the current device is revoked.
func (s *sourcePairing) Invite(ctx context.Context, address string) (code string, expires time.Time, replaced bool, err error) {
	folderID, _, err := s.receipts.Binding(ctx)
	if err != nil {
		return "", time.Time{}, false, err
	}
	code, expires, replaced, err = s.inviter.Invite(ctx, s.fingerprint, address, folderID)
	if err == nil {
		s.log.Info("pairing_invited", "replaced", replaced)
	}
	return code, expires, replaced, err
}

// Pair implements peer.Pairer. After a failure, the device stays without
// access, and repeating the request continues.
func (s *sourcePairing) Pair(ctx context.Context, fingerprint, nodeID string, secret []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	folderID, _, err := s.receipts.Binding(ctx)
	if err != nil {
		return err
	}
	device, err := s.inviter.Admit(ctx, pairing.Request{Fingerprint: fingerprint, NodeID: nodeID, Secret: secret}, folderID)
	if errors.Is(err, pairing.ErrIgnored) {
		s.ignored++
		return peer.ErrPairingIgnored
	}
	s.logIgnored()
	if errors.Is(err, pairing.ErrRefused) {
		s.log.Warn("pairing_refused")
		return peer.ErrPairingRefused
	}
	if err != nil {
		return err
	}
	s.step("admitted")
	if err := s.finish(ctx, device); err != nil {
		return err
	}
	if device.State() != pairing.StatePaired {
		s.log.Info("pairing_accepted")
	}
	return nil
}

func (s *sourcePairing) logIgnored() {
	if s.ignored > 0 {
		s.log.Warn("pairing_refused", "ignored", s.ignored)
		s.ignored = 0
	}
}

// finish forgets the receipts of every other pairing and then gives access.
func (s *sourcePairing) finish(ctx context.Context, device pairing.Device) error {
	if err := s.receipts.AcceptReceiptsFrom(ctx, device.PairingID); err != nil {
		return fmt.Errorf("reset receipts: %w", err)
	}
	s.step("receipts")
	if err := s.db.MarkPaired(ctx, device.PairingID); err != nil {
		return fmt.Errorf("give access: %w", err)
	}
	s.step("paired")
	return nil
}

// Revoke ends the access of a device and its open connections, and then
// forgets its receipts. Repeating it changes nothing.
func (s *sourcePairing) Revoke(ctx context.Context, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fingerprint, err := s.db.Revoke(ctx, deviceID)
	if err != nil {
		return err
	}
	s.step("revoked")
	s.conns.CloseKey(fingerprint)
	s.log.Info("pairing_revoked")
	// Another device may be the current one if this one was already revoked.
	if err := s.reconcile(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("access ended, but its receipts remain until a restart: %w", err)
	}
	s.step("forgotten")
	return nil
}

// reconcile makes folder.db follow pairing.db. Run it before the listener
// opens. Repeating it changes nothing.
func (s *sourcePairing) reconcile(ctx context.Context) error {
	folderID, _, err := s.receipts.Binding(ctx)
	if err != nil {
		return err
	}
	device, err := s.db.Current(ctx)
	switch {
	case err == nil && device.FolderID == folderID:
		return s.finish(ctx, device)
	case err == nil || errors.Is(err, pairing.ErrNoDevice): // None, or approved for another folder.
		return s.receipts.AcceptReceiptsFrom(ctx, "")
	default:
		return err
	}
}
