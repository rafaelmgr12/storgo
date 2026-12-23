package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/peerconn"
	"github.com/rafaelmgr12/storgo/internal/store"
	"github.com/rafaelmgr12/storgo/pkg/p2p"
)

// Count actual peer requests, independent of deduplication and cycle logs.
// Faults happen only once, on the specified page or object request.
type pullObserver struct {
	pages, gets        atomic.Int64
	dropPage, truncate int64
}

func (o *pullObserver) listen(t testing.TB, n *Node) string {
	t.Helper()
	tr := n.transfers()
	listener, err := peerconn.Listen("127.0.0.1:0", func(ctx context.Context, rw io.ReadWriter) {
		raw, err := p2p.ReadFrame(rw)
		if err != nil {
			return
		}
		req, err := decodeMessage(raw)
		if err != nil {
			return
		}
		switch req.Type {
		case "catalog":
			if o.pages.Add(1) == o.dropPage {
				return
			}
			tr.serveCatalog(ctx, rw, raw)
		case "get":
			if o.gets.Add(1) == o.truncate {
				_ = writeMessage(rw, message{Type: "object", NodeID: n.ID, ID: req.ID, Size: 8})
				_, _ = io.WriteString(rw, "half")
				return
			}
			_ = tr.sendObject(rw, req.ID)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener.Addr()
}

func TestPullPageMatrix(t *testing.T) {
	a := publishingNode(t)
	observer := &pullObserver{}
	addr := observer.listen(t, a)
	var ids []string
	for _, count := range []int{0, 1, 255, 256, 257, 512, 513} {
		for len(ids) < count {
			ids = append(ids, selectObject(t, a, fmt.Sprint(len(ids))))
		}
		root := t.TempDir()
		for _, missing := range []int{count, 0} {
			observer.gets.Store(0)
			observer.pages.Store(0)
			b, s := pullOnce(t, root, addr, a.ID)
			pages := max(1, (count+255)/256)
			if s != (cycleStats{"complete", pages, count, count - missing, missing, 0}) || observer.pages.Load() != int64(pages) || observer.gets.Load() != int64(missing) {
				t.Fatalf("count=%d summary=%+v requests=%d/%d", count, s, observer.pages.Load(), observer.gets.Load())
			}
			for _, id := range ids {
				if err := b.store.Verify(id); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestPullInterruptedScan(t *testing.T) {
	a := publishingNode(t)
	for i := 0; i < 257; i++ {
		selectObject(t, a, fmt.Sprintf("%08d", i))
	}
	for _, test := range []struct {
		name        string
		drop, short int64
	}{
		{"disconnect page two", 2, 0}, {"interrupt first object", 0, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			o := &pullObserver{dropPage: test.drop, truncate: test.short}
			addr := o.listen(t, a)
			root := t.TempDir()
			b, first := pullOnce(t, root, addr, a.ID)
			if first.Outcome != "partial" || first.Received != 256 {
				t.Fatal(first)
			}
			if entries, err := filepath.Glob(filepath.Join(root, "storage", ".object-*")); err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
			p, err := a.publisher.db.List(context.Background(), "")
			if err != nil {
				t.Fatal(err)
			}
			if test.short != 0 {
				if err := b.store.Verify(p.IDs[0]); !errors.Is(err, store.ErrObjectNotFound) {
					t.Fatal(err)
				}
			}
			before := o.gets.Load()
			b, last := pullOnce(t, root, addr, a.ID)
			if last != (cycleStats{"complete", 2, 257, 256, 1, 0}) || o.gets.Load()-before != 1 {
				t.Fatal(last)
			}
			if err := b.store.Verify(p.IDs[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPullDiskFailure(t *testing.T) {
	a := publishingNode(t)
	id := selectObject(t, a, "disk")
	root := t.TempDir()
	path := filepath.Join(root, "storage")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	// A file in place of a prefix directory causes a local lookup failure.
	prefix := filepath.Join(path, "objects")
	if err := os.WriteFile(prefix, nil, 0600); err != nil {
		t.Fatal(err)
	}
	o := &pullObserver{}
	addr := o.listen(t, a)
	_, s := pullOnce(t, root, addr, a.ID)
	if s.Outcome != "partial" || s.Failed != 1 || o.gets.Load() != 0 {
		t.Fatal(s)
	}
	if err := os.Remove(prefix); err != nil {
		t.Fatal(err)
	}
	b, s := pullOnce(t, root, addr, a.ID)
	if s.Received != 1 || b.store.Verify(id) != nil {
		t.Fatal(s)
	}
}

func BenchmarkPullWarm(b *testing.B) {
	for _, n := range []int{256, 512, 4096} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			a := publishingNode(b)
			dest := b.TempDir()
			local := store.NewObjectStore(filepath.Join(dest, "storage"))
			for i := 0; i < n; i++ {
				value := fmt.Sprint(i)
				key := selectObject(b, a, value)
				if id, err := local.Put(strings.NewReader(value)); err != nil || id != key {
					b.Fatal(id, err)
				}
			}
			if err := a.Close(); err != nil {
				b.Fatal(err)
			}
			start := time.Now()
			a, err := NewWithOptions(context.Background(), a.root, "127.0.0.1:0", Options{PublishCatalog: true})
			if err != nil {
				b.Fatal(err)
			}
			startup := time.Since(start)
			b.Cleanup(func() { a.Close() })
			observer := &pullObserver{}
			addr := observer.listen(b, a)
			pullOnce(b, dest, addr, a.ID)
			observer.pages.Store(0)
			observer.gets.Store(0)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, s := pullOnce(b, dest, addr, a.ID)
				if s.Outcome != "complete" || s.Present != n {
					b.Fatal(s)
				}
			}
			b.StopTimer()
			if observer.gets.Load() != 0 || observer.pages.Load() != int64(b.N*(n/256)) {
				b.Fatal("unexpected request count")
			}
			b.ReportMetric(float64(observer.pages.Load())/float64(b.N), "pages/op")
			b.ReportMetric(float64(startup.Microseconds())/1000, "ms/reopen")
		})
	}
}

// Manual publication may win after a puller has already requested the body.
func TestPullConcurrentPut(t *testing.T) {
	a, b := publishingNode(t), testNode(t)
	id := selectObject(t, a, "same bytes")
	requested, resume := make(chan struct{}), make(chan struct{})
	ln, err := peerconn.Listen("127.0.0.1:0", func(ctx context.Context, rw io.ReadWriter) {
		req, err := readMessage(rw)
		if err != nil || req.Type != "get" || req.ID != id {
			return
		}
		close(requested)
		select {
		case <-resume:
			_ = a.transfers().sendObject(rw, id)
		case <-ctx.Done():
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	result := make(chan error, 1)
	go func() { result <- b.transfers().fetchFrom(context.Background(), ln.Addr(), id, a.ID) }()
	select {
	case <-requested:
	case err := <-result:
		t.Fatalf("fetch ended before request: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("request timed out")
	}
	if got, err := b.Put(strings.NewReader("same bytes")); err != nil || got != id {
		t.Fatal(got, err)
	}
	close(resume)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := b.store.Verify(id); err != nil {
		t.Fatal(err)
	}
}
