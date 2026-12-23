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

func startWithOptions(t *testing.T, bin, root string, logs io.Writer, flags ...string) *binaryNode {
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
	args := []string{"serve", "-data", root, "-http", addr, "-p2p", "127.0.0.1:0"}
	cmd := exec.CommandContext(ctx, bin, append(args, flags...)...)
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
			path := filepath.Join(t.TempDir(), "cycles")
			logs, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { logs.Close() })
			root := t.TempDir()
			b := startWithOptions(t, candidate, root, logs, "-pull-from", a.peer, "-pull-id", a.id)
			deadline := time.Now().Add(5 * time.Second)
			for {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var cycle struct {
					Msg, Outcome    string
					Pages, Received int
				}
				for _, line := range bytes.Split(raw, []byte("\n")) {
					if json.Unmarshal(line, &cycle) == nil && cycle.Msg == "pull_cycle" {
						break
					}
				}
				if cycle.Msg == "pull_cycle" {
					if cycle.Outcome != "unavailable" || cycle.Pages != 0 || cycle.Received != 0 {
						t.Fatal(cycle)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("missing cycle: %s", raw)
				}
				time.Sleep(10 * time.Millisecond)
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
}
