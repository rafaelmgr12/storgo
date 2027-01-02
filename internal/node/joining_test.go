//go:build linux || darwin

package node

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/pairing"
	"github.com/rafaelmgr12/storgo/internal/peerconn"
)

func newTestKey(t *testing.T) (*peerconn.Credentials, string) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := peerconn.NewCredentials(key)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := identity.Fingerprint(public)
	if err != nil {
		t.Fatal(err)
	}
	return c, fingerprint
}

// answers decides the reply to each pairing request of a fake source.
type answers func() error

func (a answers) Pair(context.Context, string, string, []byte) error { return a() }

func (a answers) code(t *testing.T) pairing.Code {
	t.Helper()
	c, key := newTestKey(t)
	l, err := peerconn.ListenTLS("127.0.0.1:0", c, func(ctx context.Context, device string, rw io.ReadWriter) {
		peer.New(sourceKey, nil, nil).ServeKey(ctx, peer.Access{Pairer: a}, device, rw)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return pairing.Code{Secret: make([]byte, 16), Fingerprint: key, Address: l.Addr()}
}

func newDestPairing(t *testing.T) *destPairing {
	t.Helper()
	c, key := newTestKey(t)
	db, err := pairing.Open(t.Context(), filepath.Join(t.TempDir(), "pairing.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &destPairing{db: db, creds: c, peer: peer.New(deviceID, nil, nil), log: slog.New(slog.DiscardHandler)}
}

func TestJoinFollowsAnswer(t *testing.T) {
	d := newDestPairing(t)
	wantSource := func(when string, want pairing.Code) {
		t.Helper()
		s, err := d.source(t.Context())
		if want.Address == "" {
			if !errors.Is(err, peer.ErrNotPaired) {
				t.Errorf("%s: source = %+v, %v, want %v", when, s, err, peer.ErrNotPaired)
			}
		} else if err != nil || s.Addr != want.Address || s.NodeID != sourceKey {
			t.Errorf("%s: source = %+v, %v, want the node at %s", when, s, err, want.Address)
		}
	}
	wantSource("new node", pairing.Code{})
	refused := answers(func() error { return peer.ErrPairingRefused }).code(t)
	if state, err := d.Join(t.Context(), refused); !errors.Is(err, peer.ErrPairingRefused) {
		t.Errorf("refused code = %q, %v, want %v", state, err, peer.ErrPairingRefused)
	}
	if _, err := d.db.Remote(t.Context()); !errors.Is(err, pairing.ErrNotJoined) {
		t.Errorf("the refused code remains: %v", err)
	}

	var answer error = errors.New("disk full")
	code := answers(func() error { return answer }).code(t)
	for name, err := range map[string]error{"failed": answer, "ignored": peer.ErrPairingIgnored} {
		answer = err
		if state, err := d.Join(t.Context(), code); err != nil || state != pairing.StateJoining {
			t.Errorf("%s request = %q, %v, want %s", name, state, err, pairing.StateJoining)
		}
		wantSource(name, pairing.Code{})
	}
	other := code
	other.Fingerprint = sourceKey
	if state, err := d.Join(t.Context(), other); err != nil || state != pairing.StateJoining {
		t.Errorf("another key at the address = %q, %v, want %s", state, err, pairing.StateJoining)
	}

	answer = nil
	if state, err := d.Join(t.Context(), code); err != nil || state != pairing.StatePaired {
		t.Errorf("accepted code = %q, %v, want %s", state, err, pairing.StatePaired)
	}
	wantSource("paired", code)
	if _, err := d.Join(t.Context(), code); !errors.Is(err, pairing.ErrJoined) {
		t.Errorf("second code = %v, want %v", err, pairing.ErrJoined)
	}

	if err := d.Revoke(t.Context(), "another"); !errors.Is(err, pairing.ErrNoDevice) {
		t.Errorf("Revoke of another source = %v, want %v", err, pairing.ErrNoDevice)
	}
	if err := d.Revoke(t.Context(), pairing.DeviceID(code.Fingerprint)); err != nil {
		t.Error(err)
	}
	wantSource("revoked", pairing.Code{})
}

func TestLateAnswerCannotUndoCancellation(t *testing.T) {
	d := newDestPairing(t)
	var code pairing.Code
	code = answers(func() error { return d.Revoke(context.Background(), pairing.DeviceID(code.Fingerprint)) }).code(t)
	if state, err := d.Join(t.Context(), code); !errors.Is(err, pairing.ErrNotJoined) {
		t.Errorf("Join = %q, %v, want %v", state, err, pairing.ErrNotJoined)
	}
}

func TestUnansweredCodeIsRepeated(t *testing.T) {
	d := newDestPairing(t)
	calls := 0
	code := answers(func() error {
		if calls++; calls < 3 {
			return errors.New("disk full")
		}
		return nil
	}).code(t)
	if state, err := d.Join(t.Context(), code); err != nil || state != pairing.StateJoining {
		t.Fatalf("Join = %q, %v, want %s", state, err, pairing.StateJoining)
	}
	ctx, cancel := context.WithCancel(t.Context())
	tick, done := make(chan time.Time), make(chan struct{})
	go func() {
		defer close(done)
		d.run(ctx, tick)
	}()
	tick <- time.Time{} // Received only after the try at startup.
	tick <- time.Time{}
	cancel()
	<-done
	if r, err := d.db.Remote(t.Context()); err != nil || r.Attempt != nil || calls != 3 {
		t.Errorf("source = %+v, %v after %d requests, want it paired after 3", r, err, calls)
	}
}
