package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestObjectStorePutGet(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	for _, data := range [][]byte{nil, []byte("hello"), bytes.Repeat([]byte("large data"), 200000)} {
		want := sha256.Sum256(data)
		id, err := s.Put(bytes.NewReader(data))
		if err != nil || id != hex.EncodeToString(want[:]) {
			t.Fatalf("Put: id=%q err=%v", id, err)
		}
		again, err := s.Put(bytes.NewReader(data))
		if err != nil || again != id {
			t.Fatalf("duplicate Put: id=%q err=%v", again, err)
		}
		r, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if closeErr := r.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("Get: %v", err)
		}
		if err := s.Verify(id); err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	if err := filepath.Walk(filepath.Join(s.root, "objects"), func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			count++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("got %d objects, want 3", count)
	}
}

func TestObjectStoreErrorsAndIntegrity(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	for _, id := range []string{"", strings.Repeat("A", 64), strings.Repeat("g", 64), "../" + strings.Repeat("a", 61)} {
		if _, err := s.Get(id); !errors.Is(err, ErrInvalidObjectID) {
			t.Fatalf("Get(%q): %v", id, err)
		}
		if err := s.Verify(id); !errors.Is(err, ErrInvalidObjectID) {
			t.Fatalf("Verify(%q): %v", id, err)
		}
	}
	if _, err := s.Get(strings.Repeat("a", 64)); !errors.Is(err, ErrObjectNotFound) {
		t.Fatal(err)
	}
	id, err := s.Put(strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.objectPath(id), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(id); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("Verify: %v", err)
	}
	if _, err := s.Put(strings.NewReader("original")); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("Put over corrupt object: %v", err)
	}
	got, err := os.ReadFile(s.objectPath(id))
	if err != nil || string(got) != "corrupt" {
		t.Fatalf("corrupt object was changed: %q, %v", got, err)
	}
}

func TestObjectStoreRejectsNonRegularExistingObject(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	sum := sha256.Sum256([]byte("content"))
	id := hex.EncodeToString(sum[:])
	if err := os.MkdirAll(s.objectPath(id), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(strings.NewReader("content")); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("Put with directory at destination: %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read(p []byte) (int, error) {
	copy(p, "partial")
	return 7, errors.New("read failed")
}

func TestObjectStoreFailureCleansTemporaryFile(t *testing.T) {
	for _, publicationFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "read", true: "publication"}[publicationFailure], func(t *testing.T) {
			s := NewObjectStore(t.TempDir())
			var r io.Reader = failingReader{}
			if publicationFailure {
				if err := os.WriteFile(filepath.Join(s.root, "objects"), []byte("blocks directory"), 0600); err != nil {
					t.Fatal(err)
				}
				r = strings.NewReader("content")
			}
			if _, err := s.Put(r); err == nil {
				t.Fatal("expected error")
			}
			matches, err := filepath.Glob(filepath.Join(s.root, ".object-*"))
			if err != nil || len(matches) != 0 {
				t.Fatalf("temporary files: %v, %v", matches, err)
			}
		})
	}
}

func TestObjectStoreConcurrentPut(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	const n = 32
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], errs[i] = NewObjectStore(s.root).Put(strings.NewReader("same content"))
		}(i)
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil || ids[i] != ids[0] {
			t.Fatalf("Put %d: %q %v", i, ids[i], errs[i])
		}
	}
	if err := s.Verify(ids[0]); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(s.objectPath(ids[0])))
	if err != nil || len(entries) != 1 {
		t.Fatalf("objects: %d, %v", len(entries), err)
	}
}

type blockedReader struct {
	started chan struct{}
	resume  chan struct{}
	step    int
}

func (r *blockedReader) Read(p []byte) (int, error) {
	if r.step == 0 {
		r.step++
		return copy(p, "part"), nil
	}
	if r.step == 1 {
		r.step++
		close(r.started)
		<-r.resume
		return copy(p, "ial"), nil
	}
	return 0, io.EOF
}

func TestObjectStoreDoesNotPublishPartialObject(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	r := &blockedReader{started: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, err := s.Put(r); done <- err }()
	<-r.started
	sum := sha256.Sum256([]byte("partial"))
	id := hex.EncodeToString(sum[:])
	_, err := s.Get(id)
	close(r.resume)
	if putErr := <-done; putErr != nil {
		t.Fatal(putErr)
	}
	if !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("partial object visible: %v", err)
	}
	if err := s.Verify(id); err != nil {
		t.Fatal(err)
	}
}

func TestObjectStoreReopenAndCleanup(t *testing.T) {
	root := t.TempDir()
	s := NewObjectStore(root)
	id, err := s.Put(strings.NewReader("persistent"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".object-abandoned"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unrelated"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s = NewObjectStore(root)
	if err := s.Verify(id); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".object-abandoned")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary object: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "unrelated")); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(id); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkObjectStorePutDuplicate(b *testing.B) {
	s := NewObjectStore(b.TempDir())
	data := bytes.Repeat([]byte("a"), 1<<20)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Put(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkObjectStorePutNew(b *testing.B) {
	s := NewObjectStore(b.TempDir())
	data := bytes.Repeat([]byte("a"), 1<<20)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, err := s.Put(bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := os.Remove(s.objectPath(id)); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

func BenchmarkObjectStoreVerify(b *testing.B) {
	s := NewObjectStore(b.TempDir())
	data := bytes.Repeat([]byte("a"), 1<<20)
	id, err := s.Put(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Verify(id); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkObjectStoreGet(b *testing.B) {
	s := NewObjectStore(b.TempDir())
	data := bytes.Repeat([]byte("a"), 1<<20)
	id, err := s.Put(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, err := s.Get(id)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, r); err != nil {
			b.Fatal(err)
		}
		if err := r.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
