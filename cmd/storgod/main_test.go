package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func TestCLIObjectRoundTrip(t *testing.T) {
	n, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	s := httptest.NewServer(httpapi.NewHandler(n))
	defer s.Close()
	path := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	t.Setenv("STORGO_API_URL", s.URL)
	if err := run([]string{"put", path}, &output); err != nil {
		t.Fatal(err)
	}
	var response map[string]string
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	t.Setenv("STORGO_API_URL", "invalid")
	if err := run([]string{"get", "-api", s.URL, response["id"]}, &output); err != nil {
		t.Fatal(err)
	}
	if output.String() != "hello" {
		t.Fatalf("got %q", output.String())
	}
	if err := run([]string{"fetch", "-api", s.URL, strings.Repeat("a", 64)}, &output); err == nil || err.Error() != "-peer is required" {
		t.Fatalf("expected missing peer error, got %v", err)
	}
}

func TestClientReadsDefaultConfigFile(t *testing.T) {
	n, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	s := httptest.NewServer(httpapi.NewHandler(n))
	defer s.Close()
	id, err := n.Put(strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STORGO_API_URL", "")
	t.Chdir(t.TempDir())
	if err := os.WriteFile("config.yaml", []byte("api: "+s.URL+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run([]string{"get", id}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello" {
		t.Errorf("get returned %q, want %q", &out, "hello")
	}
}

func TestServeDoesNotAnnounceUnavailablePort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	t.Setenv("STORGO_DATA_DIR", t.TempDir())
	t.Setenv("STORGO_P2P_ADDR", "127.0.0.1:0")
	t.Setenv("STORGO_HTTP_ADDR", busy.Addr().String())

	var out bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := serve(ctx, nil, &out); err == nil || !strings.Contains(err.Error(), "listen for HTTP") {
		t.Fatalf("expected HTTP listen error, got %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected startup message: %q", &out)
	}
}

func TestServeReadsConfigFile(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	for _, name := range []string{"STORGO_DATA_DIR", "STORGO_P2P_ADDR", "STORGO_HTTP_ADDR", "STORGO_PUBLISH_CATALOG"} {
		t.Setenv(name, "")
	}
	root, other := t.TempDir(), t.TempDir()
	path := filepath.Join(t.TempDir(), "node.yaml")
	content := "data: " + root + "\nhttp: " + busy.Addr().String() + "\np2p: 127.0.0.1:0\npublish_catalog: true\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ env, root string }{{"", root}, {other, other}} {
		t.Setenv("STORGO_DATA_DIR", tc.env)
		if err := serve(context.Background(), []string{"-config", path}, io.Discard); err == nil || !strings.Contains(err.Error(), "listen for HTTP") {
			t.Fatalf("serve with STORGO_DATA_DIR=%q error = %v, want HTTP listen error", tc.env, err)
		}
		if _, err := os.Stat(filepath.Join(tc.root, "catalog.db")); err != nil {
			t.Errorf("serve with STORGO_DATA_DIR=%q did not use the configured directory: %v", tc.env, err)
		}
	}
}

func TestCatalogCLI(t *testing.T) {
	ctx := context.Background()
	n, err := node.NewWithOptions(ctx, t.TempDir(), "127.0.0.1:0", node.Options{PublishCatalog: true})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	s := httptest.NewServer(httpapi.NewHandler(n))
	defer s.Close()
	id, err := n.Put(strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"share", "unshare"} {
		var out bytes.Buffer
		if err := run([]string{op, "-api", s.URL, id}, &out); err != nil {
			t.Fatal(err)
		}
		want := `{"shared":true}`
		if op == "unshare" {
			want = `{"shared":false}`
		}
		if strings.TrimSpace(out.String()) != want {
			t.Fatal(out.String())
		}
	}
}

func TestCatalogConfigAndBindCleanup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("STORGO_DATA_DIR", root)
	t.Setenv("STORGO_HTTP_ADDR", l.Addr().String())
	t.Setenv("STORGO_P2P_ADDR", "127.0.0.1:0")
	t.Setenv("STORGO_PUBLISH_CATALOG", "invalid")
	if err := serve(ctx, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "STORGO_PUBLISH_CATALOG") {
		t.Fatal(err)
	}
	for _, publish := range []string{"false", "true"} {
		t.Setenv("STORGO_PUBLISH_CATALOG", publish)
		if err := serve(ctx, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "listen for HTTP") {
			t.Fatal(err)
		}
		_, err = os.Stat(filepath.Join(root, "catalog.db"))
		if (err == nil) != (publish == "true") {
			t.Fatal(publish, err)
		}
	}
}

func TestSyncCLI(t *testing.T) {
	n, err := node.NewWithOptions(t.Context(), t.TempDir(), "127.0.0.1:0", node.Options{
		SyncSource: t.TempDir(), SyncToID: strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	s := httptest.NewServer(httpapi.NewHandler(n))
	defer s.Close()
	t.Setenv("STORGO_API_URL", s.URL)

	var out bytes.Buffer
	if err := run([]string{"sync-status", "-after", "docs/a & b.pdf"}, &out); err != nil {
		t.Fatal(err)
	}
	var status struct{ Role string }
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || status.Role != "source" {
		t.Errorf("sync-status = %s, %v, want the source role", &out, err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"sync-status", "extra"}, "unexpected sync-status arguments"},
		{[]string{"sync-status", "-after", "../x"}, "invalid cursor"},
		{[]string{"sync-accept"}, "expected one"},
		{[]string{"sync-accept", strings.Repeat("a", 64)}, "HTTP 404"},
	} {
		if err := run(tt.args, io.Discard); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("run(%v) error = %v, want %q", tt.args, err, tt.want)
		}
	}
}
