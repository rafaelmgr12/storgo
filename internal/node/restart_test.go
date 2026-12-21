//go:build unix

package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestAcknowledgedReplicaSurvivesKill(t *testing.T) {
	// Run only the receiver in the child. It must never call Node.Close.
	if root := os.Getenv("STORGO_TEST_RECEIVER_ROOT"); root != "" {
		receiver, err := New(root, "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(receiver.Addr(), receiver.ID)
		select {}
	}

	sender, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	data := bytes.Repeat([]byte("acknowledged\x00\xff"), 8192)
	id, err := sender.Put(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAcknowledgedReplicaSurvivesKill$")
	cmd.Env = append(os.Environ(), "STORGO_TEST_RECEIVER_ROOT="+root)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()

	var addr, previousID string
	if _, err := fmt.Fscanln(out, &addr, &previousID); err != nil {
		t.Fatal(err)
	}
	// Replicate returns nil only after receiving a matching acknowledgement.
	if err := sender.Replicate(ctx, addr, id); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected receiver to exit by SIGKILL, got %v", err)
	}

	restarted, err := New(root, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if restarted.ID != previousID {
		t.Fatalf("node ID changed from %q to %q", previousID, restarted.ID)
	}
	r, err := restarted.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) || fmt.Sprintf("%x", sha256.Sum256(got)) != id {
		t.Fatal("acknowledged bytes or SHA-256 digest changed after restart")
	}
}
