package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/rafaelmgr12/storgo/internal/node"
)

func TestObjectAndPeerEndpoints(t *testing.T) {
	a, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	sa := httptest.NewServer(NewHandler(a))
	defer sa.Close()
	sb := httptest.NewServer(NewHandler(b))
	defer sb.Close()
	resp, err := http.Post(sa.URL+"/objects", "application/octet-stream", strings.NewReader("example"))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || result["id"] == "" {
		t.Fatalf("post: %d %v", resp.StatusCode, result)
	}
	id := result["id"]
	resp, err = http.Post(sa.URL+"/replicate/"+id+"?peer="+url.QueryEscape(b.Addr()), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replicate: %d", resp.StatusCode)
	}
	resp, err = http.Post(sa.URL+"/reconcile/"+id, "application/json", strings.NewReader(`{"peers":["`+b.Addr()+`"]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reconcile: %d", resp.StatusCode)
	}
	resp, err = http.Get(sb.URL + "/objects/" + id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || string(data) != "example" {
		t.Fatalf("get: %d %q %v", resp.StatusCode, data, err)
	}
	resp, err = http.Get(sa.URL + "/objects/invalid")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid ID: %d", resp.StatusCode)
	}
}

type zeroStream struct{}

func (zeroStream) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestTransferHTTPFailures(t *testing.T) {
	n, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	h := NewHandler(n)
	missing := strings.Repeat("0", 64)
	for _, tc := range []struct {
		method, path string
		body         io.Reader
		status       int
	}{
		{"GET", "/objects/invalid", nil, 400},
		{"GET", "/objects/", nil, 400},
		{"GET", "/objects/a/b", nil, 400},
		{"GET", "/objects%2Fa%2Fb", nil, 400},
		{"POST", "/objects", iotest.ErrReader(io.ErrUnexpectedEOF), 500},
		{"GET", "/objects/" + missing, nil, 404},
		{"POST", "/objects", io.LimitReader(zeroStream{}, maxUpload+1), 413},
		{"POST", "/replicate/" + missing + "?peer=invalid", nil, 502},
		{"POST", "/fetch/" + missing + "?peer=invalid", nil, 502},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, tc.body))
		var result struct{ Error string }
		if w.Code != tc.status || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Error == "" {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
	}
}

func TestRouteErrors(t *testing.T) {
	h := NewHandler(&node.Node{})
	for _, tc := range []struct {
		method, path string
		status       int
		allow        string
	}{
		{"GET", "/unknown", 404, ""},
		{"GET", "/metrics", 404, ""},
		{"CUSTOM", "/health", 404, ""},
		{"GET", "/health/", 404, ""},
		{"GET", "/objects", 404, ""},
		{"HEAD", "/health", 404, ""},
		{"POST", "/%6fbjects/id", 405, "GET"},
		{"HEAD", "/objects/id", 405, "GET"},
		{"CUSTOM", "/objects/id", 405, "GET"},
		{"POST", "/objects/", 405, "GET"},
		{"POST", "/objects/a/b", 405, "GET"},
		{"POST", "/objects/id", 405, "GET"},
		{"GET", "/replicate/id", 405, "POST"},
		{"GET", "/fetch/id", 405, "POST"},
		{"GET", "/reconcile/id", 405, "POST"},
		{"POST", "/fetch/id", 400, ""},
		{"POST", "/reconcile/id", 400, ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var result struct{ Error string }
		if w.Code != tc.status || w.Header().Get("Allow") != tc.allow || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Error == "" {
			t.Errorf("%s %s: %d %v %s", tc.method, tc.path, w.Code, w.Header(), w.Body)
		}
	}
}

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
			{"CUSTOM", id, 405}, {"PUT", "", 400},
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
			if expected >= 400 {
				var result struct{ Error string }
				if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Error == "" {
					t.Fatalf("%s %s: expected JSON error, got %s", tc.method, path, w.Body)
				}
			}
			wantAllow := ""
			if expected == http.StatusMethodNotAllowed {
				wantAllow = "PUT, DELETE"
			}
			if got := w.Header().Get("Allow"); got != wantAllow {
				t.Fatalf("enabled=%t method=%s Allow=%q, want %q", enabled, tc.method, got, wantAllow)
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
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/catalog/"+id, nil))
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
