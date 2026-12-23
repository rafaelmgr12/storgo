package httpapi

import (
	"context"
	"net/http/httptest"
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
