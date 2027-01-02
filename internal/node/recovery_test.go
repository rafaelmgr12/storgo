//go:build linux || darwin

package node

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/store"
)

var offlineCommands = map[string]struct {
	finish func(string, *identity.Stopped, func(string)) error
	points []string
}{
	"reset": {resetIdentity, []string{"recovered", "unpaired", "forgotten", "rotated"}},
	"leave": {leavePairedMode, []string{"recovered", "unpaired", "forgotten", "deleted"}},
}

// pairedRoot is the data directory of a stopped source with a paired device.
type pairedRoot struct {
	t             *testing.T
	root, dir     string
	nodeID, token string
	fingerprint   string
}

func newPairedRoot(t *testing.T) *pairedRoot {
	t.Helper()
	r := &pairedRoot{t: t, root: t.TempDir(), dir: t.TempDir()}
	p, err := identity.OpenPaired(r.root)
	if err != nil {
		t.Fatal(err)
	}
	r.nodeID = p.NodeID
	if r.fingerprint, err = identity.Fingerprint(p.Key.Public()); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(apitoken.Rotate(TokenPath(r.root)), p.Commit()); err != nil {
		t.Fatal(err)
	}
	if r.token, err = apitoken.Read(TokenPath(r.root)); err != nil {
		t.Fatal(err)
	}
	p.Close()

	s := r.open(r.fingerprint)
	if err := s.pair(deviceKey); err != nil {
		t.Fatal(err)
	}
	s.close()
	return r
}

func (r *pairedRoot) open(key string) *pairingTest {
	r.t.Helper()
	return openPairingFile(r.t, r.root, r.dir, pairingPath(r.root), key)
}

func (r *pairedRoot) wantFinished(command string) {
	r.t.Helper()
	if command == "leave" {
		id, err := identity.Load(r.root)
		if err != nil || id == r.nodeID {
			r.t.Errorf("open mode = %q, %v, want a new node ID", id, err)
		}
		if _, err := os.Lstat(identity.CredentialsDir(r.root)); !errors.Is(err, os.ErrNotExist) {
			r.t.Errorf("credentials remain: %v", err)
		}
		return
	}
	p, err := identity.OpenPaired(r.root)
	if err != nil {
		r.t.Fatal(err)
	}
	defer p.Close()
	fingerprint, err := identity.Fingerprint(p.Key.Public())
	if err != nil || p.NodeID == r.nodeID || fingerprint == r.fingerprint {
		r.t.Errorf("identity = %s, %v, want a new one", p.NodeID, err)
	}
	if token, err := apitoken.Read(TokenPath(r.root)); err != nil || token == r.token {
		r.t.Errorf("the API token did not change: %v", err)
	}
	s := r.open(fingerprint)
	if got := s.state(); got != "revoked no receipts" && got != "no receipts" {
		r.t.Errorf("state = %q, want no pairing", got)
	}
	s.close()
}

func (r *pairedRoot) run(command string, step func(string)) error {
	return offline(r.t.Context(), r.root, "", offlineCommands[command].finish, step)
}

// TestOfflineCrashHelper runs in a child process and kills itself at one point.
func TestOfflineCrashHelper(t *testing.T) {
	root := os.Getenv("STORGO_CRASH_DATA")
	if root == "" {
		t.Skip("runs only as a child process")
	}
	command, point, _ := strings.Cut(os.Getenv("STORGO_CRASH_POINT"), " ")
	r := &pairedRoot{t: t, root: root}
	t.Fatalf("the child survived: %v", r.run(command, killAt(point)))
}

func TestOfflineCommandCanStopAnywhere(t *testing.T) {
	for command, c := range offlineCommands {
		t.Run(command, func(t *testing.T) {
			var got []string
			r := newPairedRoot(t)
			if err := r.run(command, func(p string) { got = append(got, p) }); err != nil {
				t.Fatal(err)
			}
			r.wantFinished(command)
			if strings.Join(got, " ") != strings.Join(c.points, " ") {
				t.Errorf("points = %q, want %q", got, c.points)
			}
		})
		for _, point := range c.points {
			t.Run(command+"/"+point, func(t *testing.T) {
				t.Parallel()
				r := newPairedRoot(t)
				runUntilKilled(t, "TestOfflineCrashHelper", "STORGO_CRASH_DATA="+r.root, "STORGO_CRASH_POINT="+command+" "+point)
				if id, err := identity.Load(r.root); err == nil {
					t.Errorf("the node starts in open mode as %s", id)
				}
				if err := r.run(command, func(string) {}); err != nil {
					t.Fatal(err)
				}
				r.wantFinished(command)
			})
		}
	}
}

func TestOfflineCommandNeedsStoppedPairedNode(t *testing.T) {
	r := newPairedRoot(t)
	running, err := identity.OpenPaired(r.root)
	if err != nil {
		t.Fatal(err)
	}
	before := readTree(t, r.root)
	for command := range offlineCommands {
		if err := r.run(command, func(string) {}); err == nil {
			t.Errorf("%s ran next to a node", command)
		}
	}
	if after := readTree(t, r.root); !bytes.Equal(before, after) {
		t.Error("a refused command changed the data directory")
	}
	running.Close()

	open := t.TempDir()
	if _, err := identity.Load(open); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(ResetIdentity(t.Context(), open, ""), LeavePairedMode(t.Context(), open, "")); !errors.Is(err, identity.ErrOpenMode) {
		t.Errorf("commands on an open node = %v, want %v", err, identity.ErrOpenMode)
	}
}

func TestOfflineCommandChangesNothingWithoutItsFolder(t *testing.T) {
	r := newPairedRoot(t)
	// Make the node a destination whose disk is not mounted.
	if err := os.Remove(filepath.Join(r.root, "folder.db")); err != nil {
		t.Fatal(err)
	}
	dest, err := folder.OpenDest(t.Context(), r.root, r.dir, store.NewObjectStore(filepath.Join(r.root, "storage")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dest.Close()
	before := readTree(t, r.root)
	for name, syncDest := range map[string]string{"not mounted": t.TempDir(), "not named": ""} {
		if err := errors.Join(ResetIdentity(t.Context(), r.root, syncDest), LeavePairedMode(t.Context(), r.root, syncDest)); err == nil {
			t.Errorf("%s: the commands succeeded", name)
		}
		if after := readTree(t, r.root); !bytes.Equal(before, after) {
			t.Errorf("%s: a failed command changed the data directory", name)
		}
	}
	if err := ResetIdentity(t.Context(), r.root, r.dir); err != nil {
		t.Errorf("ResetIdentity with the folder: %v", err)
	}
}

func TestResetWithoutCredentials(t *testing.T) {
	r := newPairedRoot(t)
	if err := os.RemoveAll(identity.CredentialsDir(r.root)); err != nil {
		t.Fatal(err)
	}
	if err := ResetIdentity(t.Context(), r.root, ""); err != nil {
		t.Fatal(err)
	}
	r.wantFinished("reset")
}

// readTree returns the names and the content of every file below root.
func readTree(t *testing.T, root string) []byte {
	t.Helper()
	var b bytes.Buffer
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path)
		b.WriteString(path)
		b.Write(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
