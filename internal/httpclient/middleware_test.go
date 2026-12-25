package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func mark(name string) Middleware {
	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			req := r.Clone(r.Context())
			req.Header.Add("X-Test", name)
			return next.RoundTrip(req)
		})
	}
}

func TestMiddlewarePreservesClientAndWrapsEachRoundTrip(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := strings.Join(r.Header.Values("X-Test"), ","); got != "one,two" {
			t.Errorf("%s middleware order = %q, want one,two", r.URL.Path, got)
		}
		if r.URL.Path == "/objects/id" {
			http.Redirect(w, r, "/content", http.StatusFound)
			return
		}
		io.WriteString(w, "content")
	}))
	defer server.Close()

	base := server.Client()
	transport := base.Transport
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	base.Jar = jar
	base.Timeout = 10 * time.Second
	redirected := false
	base.CheckRedirect = func(*http.Request, []*http.Request) error {
		redirected = true
		return nil
	}
	client, err := New(server.URL, base, mark("one"), mark("two"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := client.Get(t.Context(), "id", &out); err != nil {
		t.Fatal(err)
	}
	if !redirected || out.String() != "content" {
		t.Fatalf("redirected = %t, body = %q, want true and content", redirected, out.String())
	}
	if base.Transport != transport || client.http.Timeout != base.Timeout || client.http.Jar != jar {
		t.Fatal("middleware changed the original transport or lost the timeout or cookie jar")
	}
}

func TestClientMiddlewareRoundTripWithObservedServer(t *testing.T) {
	n, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	requireHeader := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Test") != "client" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	h := httpapi.NewObservedHandler(n, slog.New(slog.DiscardHandler), requireHeader)
	server := httptest.NewServer(h)
	defer server.Close()
	client, err := New(server.URL, nil, mark("client"))
	if err != nil {
		t.Fatal(err)
	}
	if got := client.http.Timeout; got != 2*time.Minute {
		t.Errorf("timeout = %v, want two minutes", got)
	}

	data := bytes.Repeat([]byte{0, 1, 2, 255}, 1<<18)
	var out bytes.Buffer
	if err := client.Put(t.Context(), bytes.NewReader(data), &out); err != nil {
		t.Fatal(err)
	}
	var result struct{ ID string }
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := client.Get(t.Context(), result.ID, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Errorf("download differs from %d-byte upload", len(data))
	}

	resp, err := server.Client().Get(server.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("GET /metrics without header = %d, want 403", resp.StatusCode)
	}
	out.Reset()
	if err := client.do(t.Context(), http.MethodGet, "/metrics", nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `route="other",status="4xx"} 1`) {
		t.Errorf("missing rejected request in metrics: %s", &out)
	}
}

func TestMiddlewarePreservesCancellationAndZeroTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("server did not observe request cancellation")
		}
	}))
	defer server.Close()
	base := &http.Client{}
	client, err := New(server.URL, base, mark("client"))
	if err != nil {
		t.Fatal(err)
	}
	if base.Transport != nil || client.http.Timeout != 0 {
		t.Fatal("changed the original nil transport or explicit zero timeout")
	}
	if err := client.Get(ctx, "id", io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled GET = %v, want context.Canceled", err)
	}
}

func TestNewRejectsInvalidMiddleware(t *testing.T) {
	for name, mw := range map[string]Middleware{
		"nil wrapper":   nil,
		"nil transport": func(http.RoundTripper) http.RoundTripper { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := New("http://localhost", nil, mw); err == nil {
				t.Error("accepted invalid transport middleware")
			}
		})
	}
}

func TestMiddlewarePreservesPartialDownloadOnTruncation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "12")
		io.WriteString(w, "partial")
	}))
	defer server.Close()

	client, err := New(server.URL, nil, mark("download"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err = client.Get(t.Context(), "id", &out)
	if !errors.Is(err, io.ErrUnexpectedEOF) || out.String() != "partial" {
		t.Fatalf("truncated download = %q, %v, want partial and io.ErrUnexpectedEOF", out.String(), err)
	}
}
