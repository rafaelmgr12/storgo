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
	// The server prints the configured HTTP address, so reserve a port first.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, "serve", "-data", root, "-http", addr, "-p2p", "127.0.0.1:0")
	cmd.Stderr = os.Stderr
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
