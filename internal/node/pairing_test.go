//go:build linux || darwin

package node

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/pairing"
	"github.com/rafaelmgr12/storgo/internal/store"
)

var (
	sourceKey = strings.Repeat("a", 64)
	deviceKey = strings.Repeat("b", 64)
	deviceID  = strings.Repeat("c", 64)
)

// pairingTest is a source on disk without a listener.
type pairingTest struct {
	*sourcePairing
	t      *testing.T
	root   string
	dir    string
	source *folder.Source
}

func openPairingTest(t *testing.T, root, dir string) *pairingTest {
	t.Helper()
	p := &pairingTest{t: t, root: root, dir: dir}
	log := slog.New(slog.DiscardHandler)
	db, err := pairing.Open(t.Context(), filepath.Join(root, "pairing.db"), sourceKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if p.source, err = folder.OpenPairedSource(t.Context(), root, dir, store.NewObjectStore(filepath.Join(root, "storage")), log); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.source.Close() })
	p.sourcePairing = &sourcePairing{fingerprint: sourceKey, db: db, inviter: pairing.NewInviter(db, strings.Repeat("d", 64)),
		receipts: p.source, log: log, step: func(string) {}}
	return p
}

func (p *pairingTest) pair(key string) error {
	p.t.Helper()
	text, _, _, err := p.Invite(p.t.Context(), "127.0.0.1:9000")
	if err != nil {
		p.t.Fatal(err)
	}
	code, err := pairing.ParseCode(text)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.Pair(p.t.Context(), key, deviceID, code.Secret)
}

func (p *pairingTest) hasAccess(key string) bool {
	_, err := p.Authorize(p.t.Context(), key)
	return err == nil
}

// state describes both databases.
func (p *pairingTest) state() string {
	p.t.Helper()
	devices, err := p.db.Devices(p.t.Context())
	if err != nil {
		p.t.Fatal(err)
	}
	_, from, err := p.source.Binding(p.t.Context())
	if err != nil {
		p.t.Fatal(err)
	}
	var b strings.Builder
	for _, d := range devices {
		b.WriteString(d.State() + " ")
		if d.PairingID == from {
			b.WriteString("with receipts ")
		}
	}
	if from == "" {
		b.WriteString("no receipts")
	}
	return strings.TrimSpace(b.String())
}

// otherFolder is a folder.db that differs only in its folder ID.
type otherFolder struct{ receiptBook }

func (o otherFolder) Binding(ctx context.Context) (string, string, error) {
	_, from, err := o.receiptBook.Binding(ctx)
	return strings.Repeat("9", 64), from, err
}

func TestPairingNeedsBothDatabases(t *testing.T) {
	p := openPairingTest(t, t.TempDir(), t.TempDir())
	if p.hasAccess(deviceKey) {
		t.Error("access without a pairing")
	}
	if err := p.pair(deviceKey); err != nil {
		t.Fatal(err)
	}
	auth, err := p.Authorize(t.Context(), deviceKey)
	folderID, from, bindErr := p.source.Binding(t.Context())
	if want := (peer.Authorization{PairingID: from, NodeID: deviceID, FolderID: folderID}); err != nil || bindErr != nil || auth != want {
		t.Errorf("Authorize = %+v, %v, want %+v", auth, err, want)
	}
	if p.hasAccess(sourceKey) {
		t.Error("another key has access")
	}
	p.receipts = otherFolder{p.source}
	if p.hasAccess(deviceKey) {
		t.Error("access to another folder")
	}
	p.receipts = p.source

	for _, other := range []string{"", strings.Repeat("e", 64)} {
		if err := p.source.AcceptReceiptsFrom(t.Context(), other); err != nil {
			t.Fatal(err)
		}
		if p.hasAccess(deviceKey) {
			t.Errorf("access while folder.db names the pairing %q", other)
		}
	}
	if err := p.source.AcceptReceiptsFrom(t.Context(), from); err != nil || !p.hasAccess(deviceKey) {
		t.Fatalf("no access after restoring the pairing: %v", err)
	}
	if _, err := p.db.Revoke(t.Context(), pairing.DeviceID(deviceKey)); err != nil || p.hasAccess(deviceKey) {
		t.Errorf("access after a revocation in pairing.db only: %v", err)
	}
}

// failingReceipts fails until it is repaired.
type failingReceipts struct {
	receiptBook
	err error
}

func (f *failingReceipts) AcceptReceiptsFrom(ctx context.Context, sender string) error {
	if f.err != nil {
		return f.err
	}
	return f.receiptBook.AcceptReceiptsFrom(ctx, sender)
}

func TestFailedPairingGivesNoAccess(t *testing.T) {
	p := openPairingTest(t, t.TempDir(), t.TempDir())
	receipts := &failingReceipts{p.source, errors.New("disk full")}
	p.receipts = receipts
	err := p.pair(deviceKey)
	if err == nil || errors.Is(err, peer.ErrPairingRefused) || p.hasAccess(deviceKey) || p.state() != "pending no receipts" {
		t.Fatalf("Pair = %v, state %q, want a pending device without access", err, p.state())
	}
	receipts.err = nil
	if err := p.Pair(t.Context(), sourceKey, deviceID, nil); !errors.Is(err, peer.ErrPairingRefused) {
		t.Errorf("another key = %v, want %v", err, peer.ErrPairingRefused)
	}
	if err := p.Pair(t.Context(), deviceKey, deviceID, nil); err != nil || !p.hasAccess(deviceKey) {
		t.Errorf("repeated request = %v, want access", err)
	}
}
