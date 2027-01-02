package node

import (
	"context"
	"errors"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/pairing"
)

var (
	// ErrOpenMode means that the node pairs with no device.
	ErrOpenMode = errors.New("paired mode is off")
	// ErrPairingRole means that only the other node can do this.
	ErrPairingRole = errors.New("the folder sync role of this node does not allow it")
)

// StateSuspended is the state of a device that was approved for another
// folder ID than the current one. It has no access.
const StateSuspended = "suspended"

// Invitation is an open invite. Its code is a secret.
type Invitation struct {
	DeviceID  string    `json:"device_id"` // Of this node.
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
	Replaced  bool      `json:"replaced"` // An earlier code stopped working.
}

// Joined is the result of using a code.
type Joined struct {
	DeviceID string `json:"device_id"` // Of this node.
	SourceID string `json:"source_id"`
	State    string `json:"state"`
}

// Devices lists the peers of a node. The current one comes first.
type Devices struct {
	DeviceID string   `json:"device_id"` // Of this node.
	Devices  []Device `json:"devices"`
}

// Device is a peer that was approved or that this node joined.
type Device struct {
	ID        string     `json:"id"`
	State     string     `json:"state"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	PairedAt  *time.Time `json:"paired_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// Paired reports whether the node accepts only approved devices.
func (n *Node) Paired() bool { return n.paired != nil }

// TokenFile returns where a node in paired mode keeps its HTTP API token.
func (n *Node) TokenFile() string { return TokenPath(n.root) }

// Invite creates a single-use code for one new device. Without an address, the
// code names the one that this node listens on.
func (n *Node) Invite(ctx context.Context, address string) (Invitation, error) {
	if n.paired == nil {
		return Invitation{}, ErrOpenMode
	}
	if n.paired.source == nil {
		return Invitation{}, ErrPairingRole
	}
	if address == "" {
		address = n.Addr()
	}
	code, expires, replaced, err := n.paired.source.Invite(ctx, address)
	return Invitation{pairing.DeviceID(n.paired.fingerprint), code, expires.UTC(), replaced}, err
}

// Join uses a code once. If the source does not answer, the node keeps trying.
func (n *Node) Join(ctx context.Context, code string) (Joined, error) {
	if n.paired == nil {
		return Joined{}, ErrOpenMode
	}
	if n.paired.dest == nil {
		return Joined{}, ErrPairingRole
	}
	c, err := pairing.ParseCode(code)
	if err != nil {
		return Joined{}, err
	}
	state, err := n.paired.dest.Join(ctx, c)
	return Joined{pairing.DeviceID(n.paired.fingerprint), pairing.DeviceID(c.Fingerprint), state}, err
}

// SetSourceAddress changes where a destination looks for its source, whose key
// stays the same.
func (n *Node) SetSourceAddress(ctx context.Context, address string) error {
	if n.paired == nil {
		return ErrOpenMode
	}
	if n.paired.dest == nil {
		return ErrPairingRole
	}
	if err := pairing.CheckAddress(address); err != nil {
		return err
	}
	return n.paired.db.SetAddress(ctx, address)
}

// Revoke ends the access of a device, or forgets the source on a destination.
func (n *Node) Revoke(ctx context.Context, deviceID string) error {
	switch {
	case n.paired == nil:
		return ErrOpenMode
	case n.paired.source != nil:
		return n.paired.source.Revoke(ctx, deviceID)
	case n.paired.dest != nil:
		return n.paired.dest.Revoke(ctx, deviceID)
	}
	return ErrPairingRole
}

// Devices lists the approved devices on a source and the source on a
// destination.
func (n *Node) Devices(ctx context.Context) (Devices, error) {
	if n.paired == nil {
		return Devices{}, ErrOpenMode
	}
	list := Devices{DeviceID: pairing.DeviceID(n.paired.fingerprint), Devices: []Device{}}
	var err error
	switch {
	case n.paired.source != nil:
		var folderID string
		if folderID, _, err = n.folder.source.Binding(ctx); err != nil {
			return Devices{}, err
		}
		var devices []pairing.Device
		devices, err = n.paired.db.Devices(ctx)
		for _, d := range devices {
			state := d.State()
			if state != pairing.StateRevoked && d.FolderID != folderID {
				state = StateSuspended
			}
			list.Devices = append(list.Devices, Device{pairing.DeviceID(d.Fingerprint), state,
				timeOrNil(d.CreatedAt), timeOrNil(d.PairedAt), timeOrNil(d.RevokedAt)})
		}
	case n.paired.dest != nil:
		var r pairing.Remote
		if r, err = n.paired.db.Remote(ctx); errors.Is(err, pairing.ErrNotJoined) {
			return list, nil
		}
		d := Device{ID: pairing.DeviceID(r.Fingerprint), State: pairing.StatePaired}
		if r.Attempt != nil {
			d.State, d.CreatedAt = pairing.StateJoining, timeOrNil(r.Attempt.CreatedAt)
		}
		list.Devices = append(list.Devices, d)
	}
	return list, err
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

// pairedDevice returns the short ID of the peer that has access, or an empty
// string.
func (n *Node) pairedDevice(ctx context.Context) (string, error) {
	switch {
	case n.paired.source != nil:
		device, err := n.paired.source.access(ctx)
		if errors.Is(err, errNoAccess) || errors.Is(err, pairing.ErrNoDevice) {
			return "", nil
		}
		return pairing.DeviceID(device.Fingerprint), err
	case n.paired.dest != nil:
		r, err := n.paired.db.Remote(ctx)
		if errors.Is(err, pairing.ErrNotJoined) || err == nil && r.Attempt != nil {
			return "", nil
		}
		return pairing.DeviceID(r.Fingerprint), err
	}
	return "", nil
}

// SyncStatus reports the configured role and the files after one path. In
// paired mode, nothing counts as saved without a paired device.
func (n *Node) SyncStatus(ctx context.Context, after string) (folder.Status, error) {
	if n.paired == nil {
		return n.folder.status(ctx, after)
	}
	// Read the device first. A revocation after that forgets the receipts.
	device, err := n.pairedDevice(ctx)
	if err != nil {
		return folder.Status{}, err
	}
	st, err := n.folder.status(ctx, after)
	st.Device = &device
	st.AllSaved = st.AllSaved && device != ""
	return st, err
}
