package pairing

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type inviteTest struct {
	*Inviter
	t       *testing.T
	now     time.Time     // Wall clock.
	running time.Duration // Time while the computer is awake.
	folder  string
}

func newInviteTest(t *testing.T) *inviteTest {
	t.Helper()
	i := &inviteTest{Inviter: NewInviter(newTest(t), newID()), t: t, now: time.Unix(1e9, 0), folder: newID()}
	i.wall = func() time.Time { return i.now }
	i.elapsed = func() time.Duration { return i.running }
	return i
}

func (i *inviteTest) invite() (secret []byte, replaced bool) {
	i.t.Helper()
	text, _, replaced, err := i.Invite(i.t.Context(), newID(), "a:1", i.folder)
	if err != nil {
		i.t.Fatal(err)
	}
	c, err := ParseCode(text)
	if err != nil {
		i.t.Fatal(err)
	}
	return c.Secret, replaced
}

func (i *inviteTest) admit(secret []byte) (Device, error) {
	return i.Admit(i.t.Context(), Request{Fingerprint: newID(), NodeID: newID(), Secret: secret}, i.folder)
}

func (i *inviteTest) wantRefused(when string, secret []byte) {
	i.t.Helper()
	if d, err := i.admit(secret); !errors.Is(err, ErrRefused) {
		i.t.Errorf("%s: Admit = %+v, %v, want %v", when, d, err, ErrRefused)
	}
}

func TestInviteExpires(t *testing.T) {
	for name, tt := range map[string]struct {
		wall, running time.Duration
		valid         bool
	}{
		"just before":             {InviteLife - time.Second, InviteLife - time.Second, true},
		"elapsed time":            {InviteLife, InviteLife, false},
		"computer slept":          {InviteLife, time.Second, false},
		"clock went back":         {-time.Hour, InviteLife, false},
		"clock went back shortly": {-time.Hour, time.Second, true},
	} {
		i := newInviteTest(t)
		secret, _ := i.invite()
		i.now, i.running = i.now.Add(tt.wall), i.running+tt.running
		if _, err := i.admit(secret); (err == nil) != tt.valid {
			t.Errorf("%s: Admit = %v, want success %v", name, err, tt.valid)
		}
		if tt.valid {
			continue
		}
		if _, replaced := i.invite(); replaced {
			t.Errorf("%s: the next invite replaced an expired one", name)
		}
	}
}

func TestInviteWorksOnce(t *testing.T) {
	i := newInviteTest(t)
	i.wantRefused("no invite", make([]byte, secretBytes))
	first, _ := i.invite()
	second, replaced := i.invite()
	if !replaced {
		t.Error("the second invite did not report the first")
	}
	i.wantRefused("replaced", first)
	i.wantRefused("empty", nil)

	r := Request{Fingerprint: newID(), NodeID: newID(), Secret: second}
	for name, id := range map[string]string{"malformed": "x", "own": i.nodeID} {
		bad := r
		bad.NodeID = id
		if _, err := i.Admit(t.Context(), bad, i.folder); !errors.Is(err, ErrRefused) {
			t.Errorf("%s node ID: %v, want %v", name, err, ErrRefused)
		}
	}
	if _, err := i.Admit(t.Context(), r, newID()); !errors.Is(err, ErrRefused) {
		t.Errorf("another folder: %v, want %v", err, ErrRefused)
	}

	device, err := i.Admit(t.Context(), r, i.folder)
	if err != nil || device.State() != StatePending || device.Fingerprint != r.Fingerprint || device.FolderID != i.folder {
		t.Fatalf("Admit = %+v, %v, want a pending device", device, err)
	}
	i.wantRefused("used", second)
	r.Secret = nil
	if again, err := i.Admit(t.Context(), r, i.folder); err != nil || again != device {
		t.Errorf("repeated request = %+v, %v, want the same device", again, err)
	}
	if _, err := i.Admit(t.Context(), r, newID()); !errors.Is(err, ErrRefused) {
		t.Errorf("repeated request after the folder changed = %v, want %v", err, ErrRefused)
	}
	if _, _, _, err := i.Invite(t.Context(), newID(), "a:1", i.folder); !errors.Is(err, ErrDevicePresent) {
		t.Errorf("Invite with a device = %v, want %v", err, ErrDevicePresent)
	}
}

func TestRestartEndsInvite(t *testing.T) {
	i := newInviteTest(t)
	secret, _ := i.invite()
	i.Inviter = NewInviter(i.db, i.nodeID)
	i.wantRefused("after a restart", secret)
}

func TestWrongSecretsNeverBlockTheRightOne(t *testing.T) {
	i := newInviteTest(t)
	secret, _ := i.invite()
	wrong := make([]byte, secretBytes)
	for range maxWrong {
		i.wantRefused("within the limit", wrong)
	}
	for range 3 {
		if _, err := i.admit(wrong); !errors.Is(err, ErrIgnored) {
			t.Errorf("above the limit: %v, want %v", err, ErrIgnored)
		}
	}
	i.running += wrongWindow
	i.wantRefused("in the next minute", wrong)
	for range maxWrong {
		_, _ = i.admit(wrong)
	}
	if _, err := i.admit(secret); err != nil {
		t.Errorf("right secret above the limit: %v", err)
	}
}

func TestOneCodeAdmitsOneOfManyDevices(t *testing.T) {
	i := newInviteTest(t)
	secret, _ := i.invite()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for n := range errs {
		wg.Go(func() { _, errs[n] = i.admit(secret) })
	}
	wg.Wait()
	admitted := 0
	for _, err := range errs {
		if err == nil {
			admitted++
		} else if !errors.Is(err, ErrRefused) {
			t.Error(err)
		}
	}
	if admitted != 1 {
		t.Errorf("%d devices got in, want 1", admitted)
	}
}

func TestFailedWriteKeepsInviteOpen(t *testing.T) {
	i := newInviteTest(t)
	secret, _ := i.invite()
	if _, err := i.db.db.Exec("CREATE TRIGGER fail BEFORE INSERT ON devices BEGIN SELECT RAISE(ABORT, 'disk'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := i.admit(secret); err == nil || errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "disk") {
		t.Fatalf("Admit = %v, want the write error", err)
	}
	if _, err := i.db.db.Exec("DROP TRIGGER fail"); err != nil {
		t.Fatal(err)
	}
	if _, err := i.admit(secret); err != nil {
		t.Errorf("Admit after the failure = %v", err)
	}
}
