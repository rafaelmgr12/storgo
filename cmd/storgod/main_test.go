package main

import (
	"bytes"
	"encoding/json"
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
