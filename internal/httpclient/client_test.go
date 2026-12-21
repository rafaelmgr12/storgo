package httpclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientOperations(t *testing.T) {
	const (
		id     = "id/with ?%"
		peer   = "[::1]:7000&other=1"
		data   = "\x00hello\xff"
		result = "{\"id\":\"example\"}\n"
	)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/api/objects":
			b, err := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || err != nil || string(b) != data {
				t.Errorf("upload: %s %q, %v", r.Method, b, err)
			}
			w.WriteHeader(http.StatusCreated)
		case "/api/objects/id%2Fwith%20%3F%25":
			if r.Method != http.MethodGet {
				t.Errorf("download method: %s", r.Method)
			}
			io.WriteString(w, data)
			return
		case "/api/replicate/id%2Fwith%20%3F%25", "/api/fetch/id%2Fwith%20%3F%25":
			if r.Method != http.MethodPost || r.URL.Query().Get("peer") != peer || len(r.URL.Query()) != 1 {
				t.Errorf("transfer: %s %s", r.Method, r.URL)
			}
			io.WriteString(w, strings.Split(r.URL.Path, "/")[2])
			return
		default:
			t.Errorf("unexpected path: %s", r.URL)
		}
		io.WriteString(w, result)
	}))
	defer server.Close()

	c, err := New(server.URL+"/api/", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var out bytes.Buffer
	if err := c.Put(ctx, strings.NewReader(data), &out); err != nil || out.String() != result {
		t.Fatalf("put: %q, %v", &out, err)
	}
	out.Reset()
	if err := c.Get(ctx, id, &out); err != nil || out.String() != data {
		t.Fatalf("get: %q, %v", &out, err)
	}
	out.Reset()
	if err := c.Replicate(ctx, peer, id, &out); err != nil || out.String() != "replicate" {
		t.Fatalf("replicate: %q, %v", &out, err)
	}
	out.Reset()
	if err := c.Fetch(ctx, peer, id, &out); err != nil || out.String() != "fetch" {
		t.Fatalf("fetch: %q, %v", &out, err)
	}
}

func TestClientErrors(t *testing.T) {
	for _, base := range []string{"relative", "ftp://host", "http://:80", "http://host/?query", "https://host/#fragment"} {
		if _, err := New(base, nil); err == nil {
			t.Errorf("accepted invalid URL %q", base)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":"object not found"}`)
	}))
	defer server.Close()

	c, err := New(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := c.Get(context.Background(), "missing", &out); err == nil || err.Error() != "HTTP 404: object not found" || out.Len() != 0 {
		t.Fatalf("get: %q, %v", &out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Get(ctx, "id", &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
