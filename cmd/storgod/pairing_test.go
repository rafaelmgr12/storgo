//go:build linux || darwin

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

// pairedCLI runs commands against one node in paired mode.
type pairedCLI struct {
	t    *testing.T
	node *node.Node
	url  string
}

func newPairedCLI(t *testing.T, opts node.Options) *pairedCLI {
	t.Helper()
	opts.Paired, opts.Logger = true, slog.New(slog.DiscardHandler)
	n, err := node.NewWithOptions(t.Context(), t.TempDir(), "127.0.0.1:0", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	s := httptest.NewServer(httpapi.NewHandler(n))
	t.Cleanup(s.Close)
	return &pairedCLI{t, n, s.URL}
}

func (c *pairedCLI) run(in io.Reader, args ...string) (string, error) {
	c.t.Helper()
	c.t.Setenv("STORGO_API_URL", c.url)
	c.t.Setenv("STORGO_API_TOKEN_FILE", c.node.TokenFile())
	var out bytes.Buffer
	err := client(c.t.Context(), args, in, &out)
	return out.String(), err
}

func (c *pairedCLI) want(text string, in io.Reader, args ...string) string {
	c.t.Helper()
	out, err := c.run(in, args...)
	if err != nil || !strings.Contains(out, text) {
		c.t.Errorf("%v = %s, %v, want %q", args, out, err, text)
	}
	return out
}

func (c *pairedCLI) wantError(text string, in io.Reader, args ...string) {
	c.t.Helper()
	if out, err := c.run(in, args...); err == nil || !strings.Contains(err.Error(), text) {
		c.t.Errorf("%v = %s, %v, want the error %q", args, out, err, text)
	}
}

func TestPairingCLI(t *testing.T) {
	a := newPairedCLI(t, node.Options{SyncSource: t.TempDir()})
	b := newPairedCLI(t, node.Options{SyncDest: t.TempDir()})
	var invitation node.Invitation
	if err := json.Unmarshal([]byte(a.want("storgo1-", nil, "invite", "-address", a.node.Addr())), &invitation); err != nil {
		t.Fatal(err)
	}

	b.wantError("not from an argument", nil, "pair", invitation.Code)
	b.wantError("empty line", strings.NewReader("\n"), "pair")
	b.wantError("invalid pairing code", strings.NewReader("storgo1-x"), "pair")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := io.WriteString(w, invitation.Code+"\n"); err != nil { // Left open, like a terminal.
		t.Fatal(err)
	}
	defer w.Close()
	var joined node.Joined
	if err := json.Unmarshal([]byte(b.want("paired", r, "pair")), &joined); err != nil {
		t.Fatal(err)
	}

	a.want(joined.DeviceID, nil, "devices")
	b.want(invitation.DeviceID, nil, "devices")
	b.want("ok", nil, "address", a.node.Addr())
	b.wantError("HTTP 400", nil, "address", "nowhere")
	a.wantError("revoke it first", nil, "invite")
	a.want("ok", nil, "revoke", joined.DeviceID)
	a.wantError("unknown device", nil, "revoke", "../devices")
	a.wantError("unexpected devices arguments", nil, "devices", "x")
	a.wantError("expected one", nil, "revoke")
}

func TestCLIRefusesReadableToken(t *testing.T) {
	a := newPairedCLI(t, node.Options{SyncSource: t.TempDir()})
	token, err := os.ReadFile(a.node.TokenFile())
	if err != nil {
		t.Fatal(err)
	}
	readable := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(readable, token, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STORGO_API_URL", a.url)
	for file, want := range map[string]string{"": "HTTP 401", readable: "other users", readable + "-none": "API token"} {
		t.Setenv("STORGO_API_TOKEN_FILE", file)
		if err := run([]string{"devices"}, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("token file %q: %v, want %q", file, err, want)
		}
	}
	t.Setenv("STORGO_API_TOKEN_FILE", a.node.TokenFile())
	if err := run([]string{"devices", "-api", "http://node.example"}, io.Discard); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("plain remote URL: %v, want it refused", err)
	}
}

func TestTokenRotateCLI(t *testing.T) {
	a := newPairedCLI(t, node.Options{})
	old, err := os.ReadFile(a.node.TokenFile())
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(copied, old, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STORGO_DATA_DIR", filepath.Dir(filepath.Dir(a.node.TokenFile())))
	if err := run([]string{"token", "rotate"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	a.want("device_id", nil, "devices")
	t.Setenv("STORGO_API_TOKEN_FILE", copied)
	if err := run([]string{"devices"}, io.Discard); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Errorf("old token: %v, want 401", err)
	}

	t.Setenv("STORGO_DATA_DIR", t.TempDir())
	for _, args := range [][]string{{"token"}, {"token", "show"}, {"token", "rotate", "x"}, {"token", "rotate"}} {
		if err := run(args, io.Discard); err == nil {
			t.Errorf("%v succeeded without a token to rotate", args)
		}
	}
}

func TestOfflineCLI(t *testing.T) {
	a := newPairedCLI(t, node.Options{})
	root := filepath.Dir(filepath.Dir(a.node.TokenFile()))
	t.Setenv("STORGO_DATA_DIR", root)
	command := func(answer string, args ...string) error {
		return offline(t.Context(), args, strings.NewReader(answer), io.Discard)
	}
	nodeID := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, "node-id"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	if err := command("", "leave-paired-mode", "-yes"); err == nil || !strings.Contains(err.Error(), "another process") {
		t.Errorf("command next to a running node = %v, want the lock error", err)
	}
	a.node.Close()
	for _, name := range []string{"reset-identity", "leave-paired-mode"} {
		for _, answer := range []string{"", "no\n", "y\n"} {
			if err := command(answer, name); err == nil || !strings.Contains(err.Error(), "not confirmed") {
				t.Errorf("%s with the answer %q = %v, want it refused", name, answer, err)
			}
		}
		if err := command("yes\n", name, "x"); err == nil {
			t.Errorf("%s accepted an argument", name)
		}
	}
	token, err := os.ReadFile(a.node.TokenFile())
	if err != nil {
		t.Fatal(err)
	}
	if err := command("yes\n", "reset-identity"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(a.node.TokenFile()); err != nil || bytes.Equal(got, token) || nodeID() != "paired" {
		t.Errorf("after reset-identity: token %v, node-id %q, want a new token in paired mode", err, nodeID())
	}
	if err := command("", "leave-paired-mode", "-yes"); err != nil {
		t.Fatal(err)
	}
	if id := nodeID(); len(id) != 64 || id == a.node.ID {
		t.Errorf("node-id after leaving = %q, want a new node ID", id)
	}
}
