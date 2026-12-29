package httpapi

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func newProtected(t *testing.T) (handler *chi.Mux, tokenFile string, n *node.Node) {
	t.Helper()
	n, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	tokenFile = filepath.Join(t.TempDir(), "api-token")
	if err := apitoken.Rotate(tokenFile); err != nil {
		t.Fatal(err)
	}
	m := &metrics{logger: slog.New(slog.DiscardHandler), requests: make(map[metricKey]uint64)}
	return newRouter(n, m, RequireToken(tokenFile)), tokenFile, n
}

func sendWith(h http.Handler, method, path string, authorization ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, http.NoBody)
	r.Header["Authorization"] = authorization
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func readToken(t *testing.T, path string) string {
	t.Helper()
	token, err := apitoken.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// The routes come from the router, so a new one cannot be left out.
func TestEveryRouteNeedsToken(t *testing.T) {
	h, file, _ := newProtected(t)
	valid := "Bearer " + readToken(t, file)
	routes := 0
	err := chi.Walk(h, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes++
		path := strings.Replace(route, "*", strings.Repeat("a", 64), 1)
		open := route == "/health" || route == "/ready"
		if got := sendWith(h, method, path); (got.Code == http.StatusUnauthorized) == open {
			t.Errorf("%s %s without a token = %d, open route %v", method, route, got.Code, open)
		}
		if got := sendWith(h, method, path, valid); got.Code == http.StatusUnauthorized {
			t.Errorf("%s %s with the token = %d", method, route, got.Code)
		}
		return nil
	})
	if err != nil || routes < 10 {
		t.Fatalf("walked %d routes, %v", routes, err)
	}
	for _, path := range []string{"/unknown", "/health/", "//health", "/objects/../health"} {
		if got := sendWith(h, http.MethodGet, path); got.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without a token = %d, want 401", path, got.Code)
		}
	}
}

func TestTokenForms(t *testing.T) {
	h, file, _ := newProtected(t)
	token := readToken(t, file)
	for name, tt := range map[string]struct {
		header []string
		want   int
	}{
		"valid":          {[]string{"Bearer " + token}, http.StatusOK},
		"scheme case":    {[]string{"bearer " + token}, http.StatusOK},
		"no scheme":      {[]string{token}, http.StatusUnauthorized},
		"other scheme":   {[]string{"Basic " + token}, http.StatusUnauthorized},
		"empty":          {[]string{"Bearer "}, http.StatusUnauthorized},
		"truncated":      {[]string{"Bearer " + token[1:]}, http.StatusUnauthorized},
		"extra text":     {[]string{"Bearer " + token + " x"}, http.StatusUnauthorized},
		"repeated":       {[]string{"Bearer x", "Bearer " + token}, http.StatusUnauthorized},
		"without header": {nil, http.StatusUnauthorized},
	} {
		got := sendWith(h, http.MethodGet, "/metrics", tt.header...)
		if got.Code != tt.want {
			t.Errorf("%s = %d, want %d", name, got.Code, tt.want)
		}
		if challenge := got.Header().Get("WWW-Authenticate"); (challenge == "Bearer") != (tt.want == http.StatusUnauthorized) {
			t.Errorf("%s: WWW-Authenticate = %q", name, challenge)
		}
	}
}

func TestRotationAppliesToNextRequest(t *testing.T) {
	h, file, _ := newProtected(t)
	old := "Bearer " + readToken(t, file)
	if err := apitoken.Rotate(file); err != nil {
		t.Fatal(err)
	}
	if got := sendWith(h, http.MethodGet, "/metrics", old); got.Code != http.StatusUnauthorized {
		t.Errorf("old token = %d, want 401", got.Code)
	}
	if got := sendWith(h, http.MethodGet, "/metrics", "Bearer "+readToken(t, file)); got.Code != http.StatusOK {
		t.Errorf("new token = %d, want 200", got.Code)
	}
}

func TestMissingTokenFileClosesAPI(t *testing.T) {
	h, file, _ := newProtected(t)
	token := "Bearer " + readToken(t, file)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, header := range []string{token, "Bearer "} {
		if got := sendWith(h, http.MethodGet, "/metrics", header); got.Code != http.StatusServiceUnavailable {
			t.Errorf("GET /metrics = %d, want 503", got.Code)
		}
	}
	if got := sendWith(h, http.MethodGet, "/ready"); got.Code != http.StatusOK {
		t.Errorf("GET /ready = %d, want 200", got.Code)
	}
}

func TestHealthHidesNodeIDWithoutToken(t *testing.T) {
	h, file, n := newProtected(t)
	if body, _ := io.ReadAll(sendWith(h, http.MethodGet, "/health").Body); strings.Contains(string(body), n.ID) {
		t.Errorf("anonymous /health = %s, want no node ID", body)
	}
	if body, _ := io.ReadAll(sendWith(h, http.MethodGet, "/health", "Bearer "+readToken(t, file)).Body); !strings.Contains(string(body), n.ID) {
		t.Errorf("/health with the token = %s, want the node ID", body)
	}
}

func TestCheckLoopback(t *testing.T) {
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "127.1.2.3": true, "::1": true, "::ffff:127.0.0.1": true,
		"0.0.0.0": false, "::": false, "192.168.1.10": false, "fe80::1": false, "": false,
	} {
		if err := CheckLoopback(&net.TCPAddr{IP: net.ParseIP(ip), Port: 8080}); (err == nil) != want {
			t.Errorf("CheckLoopback(%q) = %v, want loopback %v", ip, err, want)
		}
	}
	if err := CheckLoopback(&net.UnixAddr{Name: "/tmp/x"}); err == nil {
		t.Error("CheckLoopback accepted another kind of address")
	}
}
