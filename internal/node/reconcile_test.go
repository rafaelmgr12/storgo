package node

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
)

func TestReconcileContinuesAfterPeerFailure(t *testing.T) {
	a, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	offline := l.Addr().String()
	l.Close()
	id, err := a.Put(strings.NewReader("replica"))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Reconcile(context.Background(), id, []string{offline, b.Addr(), b.Addr()}); err == nil {
		t.Fatal("expected failure for unavailable peer")
	}
	r, err := b.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "replica" {
		t.Fatalf("replica: %q, %v", data, err)
	}
	if err := a.Reconcile(context.Background(), id, []string{b.Addr()}); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkReconcile(b *testing.B) {
	a, err := New(b.TempDir(), "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	peer, err := New(b.TempDir(), "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer peer.Close()
	data := strings.Repeat("x", 1<<20)
	id, err := a.Put(strings.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := a.Reconcile(context.Background(), id, []string{peer.Addr()}); err != nil {
			b.Fatal(err)
		}
	}
}
