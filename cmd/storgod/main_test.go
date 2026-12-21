package main

import (
	"bytes"
	"context"
	"encoding/json"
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
