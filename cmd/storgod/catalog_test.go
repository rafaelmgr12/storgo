package main

import (
	"bytes"
	"context"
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
	args := []string{"-data", root, "-http", l.Addr().String(), "-p2p", "127.0.0.1:0"}
	t.Setenv("STORGO_PUBLISH_CATALOG", "invalid")
	if err := serve(ctx, args, io.Discard); err == nil || !strings.Contains(err.Error(), "STORGO_PUBLISH_CATALOG") {
		t.Fatal(err)
	}
	for _, flag := range []string{"-publish-catalog=false", "-publish-catalog"} {
		if err := serve(ctx, append(args, flag), io.Discard); err == nil || !strings.Contains(err.Error(), "listen for HTTP") {
			t.Fatal(err)
		}
		_, err = os.Stat(filepath.Join(root, "catalog.db"))
		if (err == nil) != (flag == "-publish-catalog") {
			t.Fatal(flag, err)
		}
	}
}
