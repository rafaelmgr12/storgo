package node

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestReconcilePreservesFailuresOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	offline := errors.New("offline")
	var calls []string
	push := func(got context.Context, addr, id string) error {
		if got != ctx || id != "object" {
			t.Fatal("request changed")
		}
		calls = append(calls, addr)
		if addr == "a" {
			return offline
		}
		cancel()
		return nil
	}
	err := reconcile(ctx, "object", []string{"a", "a", "b", "c"}, push)
	if !errors.Is(err, offline) || !errors.Is(err, context.Canceled) || !slices.Equal(calls, []string{"a", "b"}) {
		t.Fatalf("calls=%v err=%v", calls, err)
	}
}

func TestReconcileCancellationDuringLastPush(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := reconcile(ctx, "object", []string{"a"}, func(context.Context, string, string) error {
		cancel()
		return net.ErrClosed
	})
	if !errors.Is(err, net.ErrClosed) || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected both connection and cancellation errors, got %v", err)
	}
}

func TestReconcileCancelledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := reconcile(ctx, "object", []string{"a"}, func(context.Context, string, string) error {
		t.Fatal("attempted a cancelled push")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestReplicationStats(t *testing.T) {
	sender, receiver := testNode(t), testNode(t)
	id, err := sender.Put(strings.NewReader("replica"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := sender.Replicate(ctx, receiver.Addr(), id); err != nil {
		t.Fatal(err)
	}
	if got := sender.ReplicationStats(); got != (ReplicationStats{Successes: 1}) {
		t.Fatalf("direct push: %+v", got)
	}
	if got := receiver.ReplicationStats(); got != (ReplicationStats{}) {
		t.Fatalf("counted inbound push: %+v", got)
	}

	peers := []string{"invalid", receiver.Addr(), receiver.Addr()}
	if err := sender.Reconcile(ctx, id, peers); err == nil {
		t.Fatal("expected partial failure")
	}
	want := ReplicationStats{Successes: 2, Failures: 1}
	if got := sender.ReplicationStats(); got != want {
		t.Fatalf("after reconciliation: %+v, want %+v", got, want)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := sender.Reconcile(canceled, id, peers); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if err := sender.Fetch(ctx, receiver.Addr(), id); err != nil {
		t.Fatal(err)
	}
	if got := sender.ReplicationStats(); got != want {
		t.Fatalf("skipped peers or fetch changed counters: %+v", got)
	}
}

func TestReconcileAttemptsEachAddressOnce(t *testing.T) {
	a, b := testNode(t), testNode(t)
	id, err := a.Put(strings.NewReader("replica"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	attempts := make(chan int, 1)
	go func() {
		count := 0
		for {
			c, err := l.Accept()
			if err != nil {
				attempts <- count
				return
			}
			count++
			c.SetDeadline(time.Now().Add(5 * time.Second))
			b.transfers().Serve(context.Background(), c)
			c.Close()
		}
	}()
	addr := l.Addr().String()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = a.Reconcile(ctx, id, []string{"invalid", addr, addr})
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected partial failure: %v", err)
	}
	l.Close()
	select {
	case n := <-attempts:
		if n != 1 {
			t.Fatalf("got %d attempts", n)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := b.store.Verify(id); err != nil {
		t.Fatal(err)
	}
}
