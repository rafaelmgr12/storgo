package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/node"
)

func TestObservabilityAndReadiness(t *testing.T) {
	n, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := Observe(NewHandler(n), slog.New(slog.NewJSONHandler(&logs, nil)))
	request := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if got := request(http.MethodGet, "/ready").Code; got != 200 {
		t.Fatalf("ready: %d", got)
	}
	request(http.MethodGet, "/objects/secret-id?peer=secret-host")
	m := request(http.MethodGet, "/metrics")
	if !strings.Contains(m.Body.String(), `storgo_http_requests_total{method="GET",route="/objects/{id}",status="4xx"} 1`) {
		t.Fatalf("metrics: %s", m.Body.String())
	}
	if strings.Contains(m.Body.String(), "secret") || strings.Contains(logs.String(), "secret") {
		t.Fatal("unbounded or sensitive URL data was exposed")
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, "/ready").Code; got != 503 {
		t.Fatalf("closed node ready: %d", got)
	}
}
