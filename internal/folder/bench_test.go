package folder

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/store"
)

// linkedRemote connects a destination to a source in the same process, so the
// results exclude the network.
type linkedRemote struct {
	source *Source
	dest   string
	from   *store.ObjectStore
	to     *store.ObjectStore
}

func (r linkedRemote) List(ctx context.Context, after string) (Page, error) {
	return r.source.Page(ctx, after)
}

func (r linkedRemote) Unconfirmed(ctx context.Context, after string) (Page, error) {
	return r.source.Unconfirmed(ctx, after)
}

func (r linkedRemote) Fetch(_ context.Context, e Entry) error {
	body, size, err := r.from.OpenVerified(e.ObjectID)
	if err != nil {
		return err
	}
	defer body.Close()
	return r.to.PutVerified(e.ObjectID, size, body)
}

func (r linkedRemote) Confirm(ctx context.Context, receipt Receipt) error {
	return r.source.Confirm(ctx, r.dest, receipt)
}

type benchPair struct {
	source       *Source
	dest         *Dest
	from         string
	dataA, dataB string
}

func newBenchPair(b *testing.B) benchPair {
	b.Helper()
	p := benchPair{from: b.TempDir(), dataA: b.TempDir(), dataB: b.TempDir()}
	storeA := store.NewObjectStore(filepath.Join(p.dataA, "storage"))
	storeB := store.NewObjectStore(filepath.Join(p.dataB, "storage"))
	log := slog.New(slog.DiscardHandler)
	destID := newID()
	var err error
	if p.source, err = OpenSource(b.Context(), p.dataA, p.from, destID, storeA, log); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { p.source.Close() })
	p.source.wait = func(context.Context, time.Duration) {}
	if p.dest, err = OpenDest(b.Context(), p.dataB, b.TempDir(), storeB, linkedRemote{p.source, destID, storeA, storeB}, log); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { p.dest.Close() })
	return p
}

func (p benchPair) scan(b *testing.B) {
	b.Helper()
	if s := p.source.scan(b.Context()); s.outcome != "complete" {
		b.Fatalf("scan = %+v", s)
	}
}

func (p benchPair) cycle(b *testing.B) {
	b.Helper()
	if s := p.dest.cycle(b.Context()); s.outcome != "complete" {
		b.Fatalf("cycle = %+v", s)
	}
}

func BenchmarkUnchangedFolder(b *testing.B) {
	for _, files := range []int{256, 4096} {
		b.Run(fmt.Sprint(files), func(b *testing.B) {
			p := newBenchPair(b)
			for i := range files {
				dir := filepath.Join(p.from, fmt.Sprintf("dir%02d", i%64))
				if err := os.MkdirAll(dir, 0700); err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%04d", i)), fmt.Appendf(nil, "file %d", i), 0600); err != nil {
					b.Fatal(err)
				}
			}
			p.scan(b)
			p.cycle(b)
			b.Run("startup-scan", func(b *testing.B) {
				for b.Loop() {
					p.source.full = true
					p.scan(b)
				}
			})
			b.Run("scan", func(b *testing.B) {
				for b.Loop() {
					p.scan(b)
				}
			})
			b.Run("cycle", func(b *testing.B) {
				for b.Loop() {
					p.cycle(b)
				}
			})
		})
	}
}

// BenchmarkDiskUse reports the data of each node after 50 edits of 10 MB.
func BenchmarkDiskUse(b *testing.B) {
	for b.Loop() {
		p := newBenchPair(b)
		content := bytes.Repeat([]byte("0123456789"), 1_000_000)
		for i := range 50 {
			copy(content, fmt.Sprintf("edit %04d", i))
			if err := os.WriteFile(filepath.Join(p.from, "large"), content, 0600); err != nil {
				b.Fatal(err)
			}
			p.scan(b)
			p.cycle(b)
		}
		for name, data := range map[string]string{"A-MB": p.dataA, "B-MB": p.dataB} {
			b.ReportMetric(float64(sizeOf(b, data))/1e6, name)
		}
	}
}

func sizeOf(b *testing.B, dir string) (total int64) {
	b.Helper()
	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			total += info.Size()
		}
		return err
	})
	if err != nil {
		b.Fatal(err)
	}
	return total
}
