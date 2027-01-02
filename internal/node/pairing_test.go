//go:build linux || darwin

package node

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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
	closed []string // Keys whose connections were closed.
}

func (p *pairingTest) CloseKey(key string) { p.closed = append(p.closed, key) }

func openPairingTest(t *testing.T, root, dir string) *pairingTest {
	t.Helper()
	return openPairingFile(t, root, dir, filepath.Join(root, "pairing.db"), sourceKey)
}

// openPairingFile is for a node with the given key.
func openPairingFile(t *testing.T, root, dir, path, key string) *pairingTest {
	t.Helper()
	p := &pairingTest{t: t, root: root, dir: dir}
	log := slog.New(slog.DiscardHandler)
	db, err := pairing.Open(t.Context(), path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if p.source, err = folder.OpenPairedSource(t.Context(), root, dir, store.NewObjectStore(filepath.Join(root, "storage")), log); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.source.Close() })
	p.sourcePairing = &sourcePairing{fingerprint: key, db: db, inviter: pairing.NewInviter(db, strings.Repeat("d", 64)),
		receipts: p.source, conns: p, log: log, step: func(string) {}}
	return p
}

func (p *pairingTest) close() {
	p.t.Helper()
	if err := errors.Join(p.db.Close(), p.source.Close()); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pairingTest) reopen() *pairingTest {
	p.t.Helper()
	p.close()
	return openPairingTest(p.t, p.root, p.dir)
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

func TestRevokeClosesConnectionsAndForgetsReceipts(t *testing.T) {
	p := openPairingTest(t, t.TempDir(), t.TempDir())
	if err := p.pair(deviceKey); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := p.Revoke(t.Context(), pairing.DeviceID(deviceKey)); err != nil {
			t.Fatal(err)
		}
		if got := p.state(); got != "revoked no receipts" {
			t.Errorf("state = %q", got)
		}
	}
	if len(p.closed) != 2 || p.closed[0] != deviceKey {
		t.Errorf("closed %q, want the revoked key", p.closed)
	}

	// Repeating it later must not touch the next device.
	next := strings.Repeat("f", 64)
	if err := p.pair(next); err != nil {
		t.Fatal(err)
	}
	if err := p.Revoke(t.Context(), pairing.DeviceID(deviceKey)); err != nil || !p.hasAccess(next) {
		t.Errorf("the next device lost its access: %v", err)
	}
	if err := p.Revoke(t.Context(), "unknown"); !errors.Is(err, pairing.ErrNoDevice) {
		t.Errorf("Revoke of an unknown device = %v, want %v", err, pairing.ErrNoDevice)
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
	if err := p.reconcile(t.Context()); err == nil || p.hasAccess(deviceKey) {
		t.Errorf("reconcile = %v, want the same failure", err)
	}
	receipts.err = nil
	if err := p.Pair(t.Context(), sourceKey, deviceID, nil); !errors.Is(err, peer.ErrPairingRefused) {
		t.Errorf("another key = %v, want %v", err, peer.ErrPairingRefused)
	}
	if err := p.Pair(t.Context(), deviceKey, deviceID, nil); err != nil || !p.hasAccess(deviceKey) {
		t.Errorf("repeated request = %v, want access", err)
	}
}

func TestFolderReplacementSuspendsDevice(t *testing.T) {
	p := openPairingTest(t, t.TempDir(), t.TempDir())
	path := filepath.Join(p.root, "folder.db")
	p = p.reopen()
	older, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.pair(deviceKey); err != nil {
		t.Fatal(err)
	}

	// A backup of the same folder from before the pairing.
	if err := os.WriteFile(path, older, 0600); err != nil {
		t.Fatal(err)
	}
	p = p.reopen()
	if p.hasAccess(deviceKey) {
		t.Error("access before the databases agree")
	}
	if err := p.reconcile(t.Context()); err != nil || !p.hasAccess(deviceKey) {
		t.Errorf("no access to the same folder after reconciling: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	p = p.reopen()
	for range 2 {
		if err := p.reconcile(t.Context()); err != nil || p.hasAccess(deviceKey) || p.state() != "paired no receipts" {
			t.Errorf("new folder: %v, state %q, want no access", err, p.state())
		}
	}
	if err := p.Pair(t.Context(), deviceKey, deviceID, nil); !errors.Is(err, peer.ErrPairingRefused) {
		t.Errorf("Pair of a suspended device = %v, want %v", err, peer.ErrPairingRefused)
	}
	if err := p.Revoke(t.Context(), pairing.DeviceID(deviceKey)); err != nil {
		t.Fatal(err)
	}
	if err := p.pair(deviceKey); err != nil || !p.hasAccess(deviceKey) {
		t.Errorf("new approval = %v, want access", err)
	}
}

// killAt returns a step that kills this process at one point.
func killAt(point string) func(string) {
	return func(got string) {
		if got == point {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
}

// runUntilKilled runs one test in a child process that must kill itself.
func runUntilKilled(t *testing.T, test string, env ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+test+"$")
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("child = %v, want it killed: %s", err, out)
	}
}

// TestPairingCrashHelper runs in a child process and kills itself at one point.
func TestPairingCrashHelper(t *testing.T) {
	root := os.Getenv("STORGO_CRASH_DATA")
	if root == "" {
		t.Skip("runs only as a child process")
	}
	change, point, _ := strings.Cut(os.Getenv("STORGO_CRASH_POINT"), " ")
	p := openPairingTest(t, root, os.Getenv("STORGO_CRASH_DIR"))
	p.step = killAt(point)
	p.step("start")
	var err error
	if change == "pair" {
		err = p.pair(deviceKey)
	} else {
		err = p.Revoke(t.Context(), pairing.DeviceID(deviceKey))
	}
	t.Fatalf("the child survived: %v", err)
}

func TestCrashDuringPairingChange(t *testing.T) {
	for _, tt := range []struct {
		point       string
		accessFirst bool // Before the reconciliation.
		want        string
	}{
		{"pair start", false, "no receipts"},
		{"pair admitted", false, "paired with receipts"},
		{"pair receipts", false, "paired with receipts"},
		{"pair paired", true, "paired with receipts"},
		{"revoke start", true, "paired with receipts"},
		{"revoke revoked", false, "revoked no receipts"},
		{"revoke forgotten", false, "revoked no receipts"},
	} {
		t.Run(tt.point, func(t *testing.T) {
			t.Parallel()
			p := openPairingTest(t, t.TempDir(), t.TempDir())
			if strings.HasPrefix(tt.point, "revoke") {
				if err := p.pair(deviceKey); err != nil {
					t.Fatal(err)
				}
			}
			p.close()
			runUntilKilled(t, "TestPairingCrashHelper", "STORGO_CRASH_DATA="+p.root, "STORGO_CRASH_DIR="+p.dir, "STORGO_CRASH_POINT="+tt.point)

			p = openPairingTest(t, p.root, p.dir)
			if got := p.hasAccess(deviceKey); got != tt.accessFirst {
				t.Errorf("access before reconciling = %v, want %v", got, tt.accessFirst)
			}
			for range 2 {
				if err := p.reconcile(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := p.state(); got != tt.want {
					t.Errorf("state = %q, want %q", got, tt.want)
				}
				if got := p.hasAccess(deviceKey); got != strings.HasPrefix(tt.want, "paired") {
					t.Errorf("access = %v in state %q", got, tt.want)
				}
			}
		})
	}
}
