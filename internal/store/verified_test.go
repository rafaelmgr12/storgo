package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func digest(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

func TestVerifiedBody(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       error
	}{
		{"wrong", "xyz", ErrIntegrity}, {"short", "ab", io.ErrUnexpectedEOF}, {"empty", "", io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewObjectStore(t.TempDir())
			if err := s.PutVerified(digest("abc"), 3, strings.NewReader(tc.data)); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(s.root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("unexpected files: %v %v", entries, err)
			}
		})
	}
	s := NewObjectStore(t.TempDir())
	id := digest("abc")
	src := strings.NewReader("abc!")
	if err := s.PutVerified(id, 3, src); err != nil || src.Len() != 1 {
		t.Fatalf("remaining=%d err=%v", src.Len(), err)
	}
	if err := s.PutVerified(digest("xyz"), 3, strings.NewReader("abc")); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
	if err := s.Verify(id); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVerified(id, 3, strings.NewReader("xyz")); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.objectPath(id), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVerified(id, 3, strings.NewReader("abc")); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(s.objectPath(id)); err != nil || string(b) != "corrupt" {
		t.Fatalf("overwritten: %q %v", b, err)
	}
}

type unreadable struct{}

func (unreadable) Read([]byte) (int, error) { panic("unexpected read") }

func TestVerifiedArguments(t *testing.T) {
	s := NewObjectStore(filepath.Join(t.TempDir(), "new"))
	if err := s.PutVerified("", -1, unreadable{}); !errors.Is(err, ErrInvalidObjectID) {
		t.Fatal(err)
	}
	if err := s.PutVerified(digest(""), -1, unreadable{}); !errors.Is(err, ErrInvalidObjectSize) {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created root: %v", err)
	}
	if err := s.PutVerified(digest(""), 0, unreadable{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(digest("")); err != nil {
		t.Fatal(err)
	}
}

func TestVerifiedConcurrentPublication(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	id := digest("partial")
	r := &blockedReader{started: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 2)
	go func() { done <- s.PutVerified(id, 7, r) }()
	<-r.started
	_, err := s.Get(id)
	go func() { _, err := s.Put(strings.NewReader("partial")); done <- err }()
	close(r.resume)
	if !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("visible before publication: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Verify(id); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(s.objectPath(id)))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v: %v", entries, err)
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func TestPublishFailures(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	failure := errors.New("sync failed")
	want := &expectation{digest("abc"), 3}
	_, err := s.publish(strings.NewReader("abc"), want, func(string) error { return failure })
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := s.Verify(want.id); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVerified(want.id, 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}

	copyErr := errors.New("copy failed")
	src := readFunc(func([]byte) (int, error) {
		paths, err := filepath.Glob(filepath.Join(s.root, ".object-*"))
		if err != nil || len(paths) != 1 {
			t.Fatalf("staging: %v %v", paths, err)
		}
		path := paths[0]
		if err := os.Rename(path, path+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(path, "block"), 0700); err != nil {
			t.Fatal(err)
		}
		return 0, copyErr
	})
	err = s.PutVerified(want.id, 3, src)
	var cleanup *os.PathError
	if !errors.Is(err, copyErr) || !errors.As(err, &cleanup) || cleanup.Op != "remove" {
		t.Fatalf("joined failure: %v", err)
	}
}

func TestOpenVerifiedUsesSameHandle(t *testing.T) {
	s := NewObjectStore(t.TempDir())
	id, err := s.Put(strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	r, n, err := s.OpenVerified(id)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	path := s.objectPath(id)
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "original" || n != 8 {
		t.Fatalf("read %q size %d: %v", got, n, err)
	}
	for key, want := range map[string]error{"bad": ErrInvalidObjectID, strings.Repeat("f", 64): ErrObjectNotFound, id: ErrIntegrity} {
		reader, size, err := s.OpenVerified(key)
		if reader != nil || size != 0 || !errors.Is(err, want) {
			t.Fatalf("%q: %v %d %v", key, reader, size, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenVerified(id); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("directory: %v", err)
	}
}
