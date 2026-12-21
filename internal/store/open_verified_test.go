package store

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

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
