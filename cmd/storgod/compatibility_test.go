package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBinaryCompatibility runs only when both independently built binaries
// are supplied. Each case gets fresh roots, including empty-object transfers.
func TestBinaryCompatibility(t *testing.T) {
	base, candidate := os.Getenv("STORGO_BASELINE_BIN"), os.Getenv("STORGO_CANDIDATE_BIN")
	if base == "" && candidate == "" {
		t.Skip("set STORGO_BASELINE_BIN and STORGO_CANDIDATE_BIN")
	}
	if base == "" || candidate == "" {
		t.Fatal("both binary paths are required")
	}
	for _, op := range []string{"replicate", "fetch"} {
		for _, initiator := range []string{"base", "candidate"} {
			for _, payload := range []string{"empty", "binary"} {
				t.Run(op+"/"+initiator+"/"+payload, func(t *testing.T) {
					root := t.TempDir()
					old := startBinary(t, base, t.TempDir())
					next := startBinary(t, candidate, root)
					local, remote := old, next
					if initiator == "candidate" {
						local, remote = next, old
					}
					source, dest := local, remote
					if op == "fetch" {
						source, dest = remote, local
					}
					var data []byte
					if payload == "binary" {
						data = bytes.Repeat([]byte(t.Name()+"\x00\xff"), 1024)
					}
					id := fmt.Sprintf("%x", sha256.Sum256(data))
					var result struct{ ID string }
					if err := json.Unmarshal(source.request(t, "POST", "/objects", data, 201), &result); err != nil || result.ID != id {
						t.Fatalf("upload: %+v %v", result, err)
					}
					path := "/objects/" + id
					dest.request(t, "GET", path, nil, 404)
					local.request(t, "POST", "/"+op+"/"+id+"?peer="+remote.peer, nil, 200)
					verify := func(n *binaryNode) {
						got := n.request(t, "GET", path, nil, 200)
						if !bytes.Equal(got, data) || fmt.Sprintf("%x", sha256.Sum256(got)) != id {
							t.Fatal("download mismatch")
						}
					}
					verify(dest)
					next.stop(t)
					rollback := startBinary(t, base, root)
					if rollback.id != next.id {
						t.Fatal("identity changed on rollback")
					}
					verify(rollback)
				})
			}
		}
	}
}

type binaryNode struct {
	api, peer, id string
	cmd           *exec.Cmd
	client        *http.Client
}

func (n *binaryNode) request(t *testing.T, method, path string, data []byte, status int) []byte {
	t.Helper()
	req, err := http.NewRequest(method, n.api+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := n.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Fatalf("%s %s: status %d, err %v", method, path, resp.StatusCode, err)
	}
	return b
}

func (n *binaryNode) stop(t *testing.T) {
	t.Helper()
	if n.cmd.ProcessState != nil {
		return
	}
	n.client.CloseIdleConnections()
	if err := n.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Error(err)
	}
	if err := n.cmd.Wait(); err != nil {
		t.Error(err)
	}
}

func startBinary(t *testing.T, bin, root string) *binaryNode {
	t.Helper()
	return startWithOptions(t, bin, root, os.Stderr)
}

func startWithOptions(t *testing.T, bin, root string, logs io.Writer, env ...string) *binaryNode {
	t.Helper()
	// The server prints the configured HTTP address, so reserve a port first.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, "serve")
	cmd.Env = append(os.Environ(), "STORGO_DATA_DIR="+root, "STORGO_HTTP_ADDR="+addr, "STORGO_P2P_ADDR=127.0.0.1:0")
	cmd.Env = append(cmd.Env, env...)
	cmd.Stderr = logs
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	n := &binaryNode{api: "http://" + addr, cmd: cmd, client: &http.Client{Timeout: 5 * time.Second}}
	t.Cleanup(func() { n.stop(t) })
	if _, err := fmt.Fscanf(out, "node %s listening on P2P %s and HTTP %s\n", &n.id, &n.peer, &addr); err != nil {
		t.Fatal(err)
	}
	persisted, err := os.ReadFile(filepath.Join(root, "node-id"))
	if err != nil || strings.TrimSpace(string(persisted)) != n.id {
		t.Fatalf("node ID: %v", err)
	}
	deadline := time.After(5 * time.Second)
	for {
		resp, err := n.client.Get(n.api + "/health")
		if err == nil {
			var health struct {
				ID string `json:"node_id"`
			}
			err = json.NewDecoder(resp.Body).Decode(&health)
			resp.Body.Close()
			if err != nil || health.ID != n.id {
				t.Fatal("HTTP server identity mismatch")
			}
			return n
		}
		select {
		case <-deadline:
			t.Fatal(err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Opt in with the same two binaries as TestBinaryCompatibility.
func TestPullCompatibility(t *testing.T) {
	base, candidate := os.Getenv("STORGO_BASELINE_BIN"), os.Getenv("STORGO_CANDIDATE_BIN")
	if base == "" && candidate == "" {
		t.Skip("set STORGO_BASELINE_BIN and STORGO_CANDIDATE_BIN")
	}
	if base == "" || candidate == "" {
		t.Fatal("both binary paths are required")
	}
	for _, key := range []string{"STORGO_PUBLISH_CATALOG", "STORGO_PULL_FROM", "STORGO_PULL_ID"} {
		t.Setenv(key, "")
	}
	for name, binary := range map[string]string{"legacy": base, "disabled": candidate} {
		t.Run(name, func(t *testing.T) {
			a := startBinary(t, binary, t.TempDir())
			root := t.TempDir()
			b, cycle := startPullBinary(t, candidate, root, a)
			if cycle.Outcome != "unavailable" || cycle.Pages != 0 || cycle.Received != 0 {
				t.Fatal(cycle)
			}
			b.request(t, "GET", "/ready", nil, 200)
			for _, op := range []string{"replicate", "fetch", "reconcile"} {
				src, dst := b, a
				if op == "fetch" {
					src, dst = a, b
				}
				data := []byte(op)
				id := fmt.Sprintf("%x", sha256.Sum256(data))
				src.request(t, "POST", "/objects", data, 201)
				dst.request(t, "GET", "/objects/"+id, nil, 404)
				a.request(t, "PUT", "/catalog/"+id, nil, 404)
				if op == "reconcile" {
					b.request(t, "POST", "/reconcile/"+id, []byte(fmt.Sprintf(`{"peers":[%q]}`, a.peer)), 200)
				} else {
					b.request(t, "POST", "/"+op+"/"+id+"?peer="+a.peer, nil, 200)
				}
				if !bytes.Equal(dst.request(t, "GET", "/objects/"+id, nil, 200), data) {
					t.Fatal(op)
				}
			}
			b.stop(t)
			old := startBinary(t, base, root)
			if old.id != b.id {
				t.Fatal("identity changed")
			}
			for _, value := range []string{"replicate", "fetch", "reconcile"} {
				key := fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
				if string(old.request(t, "GET", "/objects/"+key, nil, 200)) != value {
					t.Fatal(value)
				}
			}
		})
	}

	// Both versions must support publishing for these cross-version cases.
	t.Run("published", func(t *testing.T) {
		for _, tc := range []struct{ name, source, destination string }{
			{"baseline-to-candidate", base, candidate},
			{"candidate-to-baseline", candidate, base},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a := startWithOptions(t, tc.source, t.TempDir(), io.Discard, "STORGO_PUBLISH_CATALOG=true")
				data := []byte(t.Name() + "\x00\xff")
				id := fmt.Sprintf("%x", sha256.Sum256(data))
				a.request(t, "POST", "/objects", data, 201)
				a.request(t, "PUT", "/catalog/"+id, nil, 200)
				private := []byte("unselected")
				a.request(t, "POST", "/objects", private, 201)
				root := t.TempDir()
				b, cycle := startPullBinary(t, tc.destination, root, a)
				if cycle.Outcome != "complete" || cycle.Pages != 1 || cycle.Advertised != 1 || cycle.Received != 1 || cycle.Failed != 0 {
					t.Fatal(cycle)
				}
				if got := b.request(t, "GET", "/objects/"+id, nil, 200); !bytes.Equal(got, data) {
					t.Fatal("pull changed object bytes")
				}
				b.request(t, "GET", fmt.Sprintf("/objects/%x", sha256.Sum256(private)), nil, 404)
				b.stop(t)
				_, next := startPullBinary(t, tc.destination, root, a)
				if next.Outcome != "complete" || next.Present != 1 || next.Received != 0 || next.Failed != 0 {
					t.Fatal(next)
				}
			})
		}
	})
}

type binaryCycle struct {
	Msg, Outcome                                 string
	Pages, Advertised, Present, Received, Failed int
}

// Wait for the first cycle, which may finish before HTTP is ready.
func startPullBinary(t *testing.T, bin, root string, source *binaryNode) (*binaryNode, binaryCycle) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cycles")
	logs, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logs.Close() })
	n := startWithOptions(t, bin, root, logs, "STORGO_PULL_FROM="+source.peer, "STORGO_PULL_ID="+source.id)
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(raw, []byte("\n")) {
			var cycle binaryCycle
			if json.Unmarshal(line, &cycle) == nil && cycle.Msg == "pull_cycle" {
				return n, cycle
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing cycle: %s", raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestPairedMarkerCompatibility checks that no version starts in open mode on
// the data directory of a paired node. Older binaries are optional.
func TestPairedMarkerCompatibility(t *testing.T) {
	bins := map[string]string{"current": os.Args[0]}
	for _, name := range []string{"BASELINE", "FOLDER_V1", "PREVIOUS_RUNNER", "CANDIDATE"} {
		if bin := os.Getenv("STORGO_" + name + "_BIN"); bin != "" {
			bins[name] = bin
		}
	}
	for name, bin := range bins {
		for _, sync := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/sync=%v", name, sync), func(t *testing.T) {
				root, dir := t.TempDir(), t.TempDir()
				path := filepath.Join(root, "node-id")
				if err := os.WriteFile(path, []byte("paired\n"), 0600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, bin, "serve")
				cmd.Env = append(os.Environ(), "STORGO_TEST_AS_MAIN=1", "STORGO_DATA_DIR="+root,
					"STORGO_HTTP_ADDR=127.0.0.1:0", "STORGO_P2P_ADDR=127.0.0.1:0")
				if sync {
					cmd.Env = append(cmd.Env, "STORGO_SYNC_SOURCE="+dir, "STORGO_SYNC_TO_ID="+strings.Repeat("a", 64))
				}
				out, err := cmd.CombinedOutput()
				if err == nil || ctx.Err() != nil {
					t.Errorf("serve = %v, %v, want an early failure\n%s", err, ctx.Err(), out)
				}
				if !bytes.Contains(out, []byte("invalid node identity")) && !bytes.Contains(out, []byte("leave-paired-mode")) {
					t.Errorf("output = %q, want the identity error", out)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != "paired\n" {
					t.Errorf("node-id = %q, %v, want the marker", got, err)
				}
			})
		}
	}
}
