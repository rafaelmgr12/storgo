package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func startFolderNode(t *testing.T, root string, opts node.Options) *node.Node {
	t.Helper()
	opts.Logger = slog.New(slog.DiscardHandler)
	n, err := node.NewWithOptions(t.Context(), root, "127.0.0.1:0", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return n
}

func send(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func waitForStatus(t *testing.T, h http.Handler, what string, ok func(folder.Status) bool) folder.Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w := send(h, http.MethodGet, "/sync/status", "")
		var st folder.Status
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, %v", w.Code, w.Body, err)
		}
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %s", what, w.Body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSyncRoutesWithoutRole(t *testing.T) {
	h := NewHandler(startFolderNode(t, t.TempDir(), node.Options{}))
	for _, tt := range []struct{ method, path string }{
		{http.MethodGet, "/sync/status"},
		{http.MethodPut, "/sync/source/" + strings.Repeat("a", 64)},
		{http.MethodGet, "/sync/source/" + strings.Repeat("a", 64)},
	} {
		if w := send(h, tt.method, tt.path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", tt.method, tt.path, w.Code)
		}
	}
}

func TestSyncStatusAndAccept(t *testing.T) {
	rootA, rootB, dirA, dirB := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	idA, err := identity.Load(rootA)
	if err != nil {
		t.Fatal(err)
	}
	idB, err := identity.Load(rootB)
	if err != nil {
		t.Fatal(err)
	}
	startA := func() (*node.Node, http.Handler) {
		n := startFolderNode(t, rootA, node.Options{SyncSource: dirA, SyncToID: idB})
		return n, NewHandler(n)
	}
	var logs bytes.Buffer
	startB := func(a *node.Node) (*node.Node, http.Handler) {
		n := startFolderNode(t, rootB, node.Options{SyncDest: dirB, SyncFrom: a.Addr(), SyncFromID: idA})
		return n, NewObservedHandler(n, slog.New(slog.NewJSONHandler(&logs, nil)))
	}

	a, ha := startA()
	first := waitForStatus(t, ha, "the first scan", func(s folder.Status) bool { return s.ScannedAt != nil })
	if first.Role != folder.RoleSource || !first.AllSaved || first.Files == nil {
		t.Errorf("status of an empty folder = %+v", first)
	}
	if w := send(ha, http.MethodPut, "/sync/source/"+first.FolderID, ""); w.Code != http.StatusNotFound {
		t.Errorf("accept on the source = %d, want 404", w.Code)
	}
	b, hb := startB(a)
	waitForStatus(t, hb, "the first cycle", func(s folder.Status) bool { return s.FolderID == first.FolderID })

	// The source loses its index.
	for _, n := range []*node.Node{b, a} {
		if err := n.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if w := send(hb, http.MethodGet, "/sync/status", ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("status of a closed node = %d, want 503", w.Code)
	}
	if err := os.Remove(filepath.Join(rootA, "folder.db")); err != nil {
		t.Fatal(err)
	}
	a, _ = startA()
	_, hb = startB(a)
	seen := waitForStatus(t, hb, "the new folder ID", func(s folder.Status) bool { return s.SeenFolderID != "" }).SeenFolderID

	for _, tt := range []struct {
		name, method, id, body string
		want                   int
	}{
		{"wrong method", http.MethodPost, seen, "", http.StatusMethodNotAllowed},
		{"body", http.MethodPut, seen, "{}", http.StatusBadRequest},
		{"malformed ID", http.MethodPut, "secret-id", "", http.StatusBadRequest},
		{"ID that B has not seen", http.MethodPut, strings.Repeat("a", 64), "", http.StatusConflict},
		{"new ID", http.MethodPut, seen, "", http.StatusOK},
		{"new ID again", http.MethodPut, seen, "", http.StatusOK},
	} {
		if w := send(hb, tt.method, "/sync/source/"+tt.id, tt.body); w.Code != tt.want {
			t.Errorf("%s = %d %s, want %d", tt.name, w.Code, w.Body, tt.want)
		}
	}
	if w := send(hb, http.MethodGet, "/sync/status?after=../secret-path", ""); w.Code != http.StatusBadRequest {
		t.Errorf("invalid cursor = %d, want 400", w.Code)
	}
	send(hb, http.MethodGet, "/sync/status?after=secret-path", "")

	metrics := send(hb, http.MethodGet, "/metrics", "").Body.String()
	for _, route := range []string{`route="/sync/status"`, `route="/sync/source/{id}"`} {
		if !strings.Contains(metrics, route) {
			t.Errorf("metrics lack %s: %s", route, metrics)
		}
	}
	for _, secret := range []string{"secret", seen} {
		if strings.Contains(metrics, secret) || strings.Contains(logs.String(), secret) {
			t.Errorf("request logs or metrics contain %q", secret)
		}
	}
}
