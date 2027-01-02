package pairing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/store"
)

const (
	// InviteLife is how long a code works.
	InviteLife = 10 * time.Minute

	wrongWindow = time.Minute
	maxWrong    = 10
)

var (
	// ErrRefused means that the code of a device does not work.
	ErrRefused = errors.New("pairing refused")
	// ErrIgnored is like ErrRefused after too many wrong codes. Close the
	// connection without an answer.
	ErrIgnored = errors.New("pairing ignored")
)

// Inviter admits one new device to the folder of a source. The open invite is
// only in memory, so a restart ends it. It is safe for concurrent use.
type Inviter struct {
	db     *DB
	nodeID string
	// The wall clock also counts while the computer sleeps, and the elapsed
	// time does not change with the clock. An invite ends with the first.
	wall    func() time.Time
	elapsed func() time.Duration

	// mu is held during database writes, so that one code admits one device.
	mu         sync.Mutex
	open       *invite
	wrong      int
	wrongSince time.Duration
}

type invite struct {
	secret   [sha256.Size]byte
	folderID string
	wall     time.Time
	elapsed  time.Duration
}

// NewInviter returns an Inviter without an open invite for the node nodeID.
func NewInviter(db *DB, nodeID string) *Inviter {
	start := time.Now()
	return &Inviter{db: db, nodeID: nodeID,
		wall:    func() time.Time { return time.Now().Round(0) },
		elapsed: func() time.Duration { return time.Since(start) },
	}
}

// Invite opens an invite to a folder and reports whether it replaced another
// one. It returns ErrDevicePresent until the current device is revoked.
func (i *Inviter) Invite(ctx context.Context, fingerprint, address, folderID string) (code string, expires time.Time, replaced bool, err error) {
	c := Code{Secret: make([]byte, secretBytes), Fingerprint: fingerprint, Address: address}
	_, _ = rand.Read(c.Secret) // It never fails since Go 1.24.
	if code, err = c.Encode(); err != nil {
		return "", time.Time{}, false, err
	}

	i.mu.Lock()
	defer i.mu.Unlock()
	if _, err := i.db.Current(ctx); !errors.Is(err, ErrNoDevice) {
		if err == nil {
			err = ErrDevicePresent
		}
		return "", time.Time{}, false, err
	}
	replaced = i.valid()
	i.open = &invite{secret: sha256.Sum256(c.Secret), folderID: folderID, wall: i.wall(), elapsed: i.elapsed()}
	return code, i.open.wall.Add(InviteLife), replaced, nil
}

// valid reports whether an invite is open.
func (i *Inviter) valid() bool {
	return i.open != nil && i.elapsed()-i.open.elapsed < InviteLife && i.wall().Sub(i.open.wall) < InviteLife
}

// Request is what a device sends to use a code. The connection proved its key.
type Request struct {
	Fingerprint, NodeID string
	Secret              []byte
}

// Admit records the device of a valid request as pending and ends the invite.
// For the current device it returns that one instead, so a device can repeat
// its request after losing an answer. folderID is the current folder.
//
// Wrong requests never end an invite. They return ErrRefused or ErrIgnored.
func (i *Inviter) Admit(ctx context.Context, r Request, folderID string) (Device, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	device, err := i.db.Current(ctx)
	switch {
	case err == nil && device.Fingerprint == r.Fingerprint && device.FolderID == folderID:
		return device, nil
	case err != nil && !errors.Is(err, ErrNoDevice):
		return Device{}, err
	}

	got := sha256.Sum256(r.Secret)
	if !i.valid() || subtle.ConstantTimeCompare(got[:], i.open.secret[:]) != 1 ||
		i.open.folderID != folderID || !store.ValidObjectID(r.NodeID) || r.NodeID == i.nodeID {
		return Device{}, i.refuse()
	}
	if device, err = i.db.addPending(ctx, r.Fingerprint, r.NodeID, folderID); err != nil {
		return Device{}, err
	}
	i.open = nil
	return device, nil
}

func (i *Inviter) refuse() error {
	if now := i.elapsed(); i.wrong == 0 || now-i.wrongSince >= wrongWindow {
		i.wrong, i.wrongSince = 0, now
	}
	i.wrong++
	if i.wrong > maxWrong {
		return ErrIgnored
	}
	return ErrRefused
}
