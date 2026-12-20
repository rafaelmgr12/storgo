package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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
	if err != nil || resp.StatusCode != 200 || string(data) != "example" {
		t.Fatalf("get: %d %q %v", resp.StatusCode, data, err)
	}
	resp, err = http.Get(sa.URL + "/objects/invalid")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("invalid ID: %d", resp.StatusCode)
	}
}
