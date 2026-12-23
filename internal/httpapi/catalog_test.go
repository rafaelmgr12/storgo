package httpapi

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/node"
)

func TestSelection(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		n, err := node.NewWithOptions(context.Background(), t.TempDir(), "127.0.0.1:0", node.Options{PublishCatalog: enabled})
		if err != nil {
			t.Fatal(err)
		}
		defer n.Close()
		h := NewHandler(n)
		id, err := n.Put(strings.NewReader("hello"))
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			method, key string
			status      int
		}{
			{"PUT", "bad", 400}, {"GET", id, 405}, {"PUT", strings.Repeat("b", 64), 404},
			{"PUT", id, 200}, {"PUT", id, 200}, {"DELETE", id, 200}, {"DELETE", id, 200},
		} {
			w := httptest.NewRecorder()
			path := "/catalog/" + tc.key
			h.ServeHTTP(w, httptest.NewRequest(tc.method, path, nil))
			expected := tc.status
			if !enabled {
				expected = 404
			}
			if w.Code != expected {
				t.Fatal(tc, w.Code)
			}
			if route, _ := matchRoute(path); route != "/catalog/{id}" {
				t.Fatal(route)
			}
		}
		r, err := n.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
	}
}

func TestSelectionFailures(t *testing.T) {
	root := t.TempDir()
	n, err := node.NewWithOptions(context.Background(), root, "127.0.0.1:0", node.Options{PublishCatalog: true})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	h := NewHandler(n)
	check := func(id string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("PUT", "/catalog/"+id, nil))
		if w.Code != want || strings.Contains(w.Body.String(), root) {
			t.Fatalf("want %d, got %d %s", want, w.Code, w.Body)
		}
	}
	id, err := n.Put(strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "storage", "objects", id[:2], id)
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	check(id, 409)
	// Force a read error even as root by replacing a prefix directory with a file.
	prefix := filepath.Dir(path)
	if err := os.Rename(prefix, prefix+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefix, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check(id, 500)
	if err := os.Remove(prefix); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(prefix+".bak", prefix); err != nil {
		t.Fatal(err)
	}
	if !testing.Short() {
		data, err := os.CreateTemp(t.TempDir(), "oversize")
		if err != nil {
			t.Fatal(err)
		}
		defer data.Close()
		if err := data.Truncate((64 << 20) + 1); err != nil {
			t.Fatal(err)
		}
		key, err := n.Put(data)
		if err != nil {
			t.Fatal(err)
		}
		check(key, 413)
	}
	key, err := n.Put(strings.NewReader("valid"))
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	check(key, 503)
}
