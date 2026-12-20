package node

import (
	"context"
	"strings"
	"testing"
)

// BenchmarkReconcileFirstPublication excludes peer setup and teardown.
// Each destination has an empty store when the timed transfer begins.
func BenchmarkReconcileFirstPublication(b *testing.B) {
	source, err := New(b.TempDir(), "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer source.Close()
	const size = 1 << 20
	id, err := source.Put(strings.NewReader(strings.Repeat("x", size)))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(size)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		dest, err := New(b.TempDir(), "127.0.0.1:0")
		if err != nil {
			b.Fatal(err)
		}
		peers := []string{dest.Addr()}
		b.StartTimer()
		err = source.Reconcile(context.Background(), id, peers)
		b.StopTimer()
		closeErr := dest.Close()
		if err != nil {
			b.Fatal(err)
		}
		if closeErr != nil {
			b.Fatal(closeErr)
		}
	}
}
