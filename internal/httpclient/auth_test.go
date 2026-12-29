package httpclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newWithToken(t *testing.T, base string, client *http.Client) (*Client, error) {
	t.Helper()
	c, err := New(base, client)
	if err != nil {
		t.Fatal(err)
	}
	return c.WithToken("secret")
}

func TestTokenAuthorizesRequests(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
	}))
	defer server.Close()
	plain, err := New(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	authorized, err := plain.WithToken("secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Client{authorized, plain} {
		if err := c.SyncStatus(t.Context(), "", io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] != "Bearer secret" || got[1] != "" {
		t.Errorf("Authorization = %q, want only the first request authorized", got)
	}
}

func TestTokenNeedsLoopbackOrHTTPS(t *testing.T) {
	for base, want := range map[string]bool{
		"http://127.0.0.1:8080":      true,
		"http://[::1]:8080":          true,
		"http://LocalHost:8080/api":  true,
		"https://node.example":       true,
		"http://node.example":        false,
		"http://192.168.1.10:8080":   false,
		"http://0.0.0.0:8080":        false,
		"http://localhost.example":   false,
		"http://127.0.0.1.example":   false,
		"http://127.0.0.1@evil.test": false,
	} {
		if _, err := newWithToken(t, base, nil); (err == nil) != want {
			t.Errorf("WithToken for %s = %v, want accepted %v", base, err, want)
		}
	}
}

func TestTokenNeverFollowsRedirect(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked = true }))
	defer other.Close()
	server := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer server.Close()

	// The caller's client stays unchanged, even if it follows redirects.
	base := &http.Client{}
	c, err := newWithToken(t, server.URL, base)
	if err != nil {
		t.Fatal(err)
	}
	err = c.SyncStatus(t.Context(), "", io.Discard)
	if err == nil || strings.Contains(err.Error(), "secret") || leaked {
		t.Errorf("error = %v, request reached the other server %v, want a refusal", err, leaked)
	}
	if base.CheckRedirect != nil {
		t.Error("WithToken changed the client of the caller")
	}
}
