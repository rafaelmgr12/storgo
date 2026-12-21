package httpapi

import (
	"bytes"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestReplicationMetrics(t *testing.T) {
	sender, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	receiver, err := node.New(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	offline := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	id, err := sender.Put(strings.NewReader("replica"))
	if err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	h := Observe(NewHandler(sender), slog.New(slog.NewJSONHandler(&logs, nil)))
	request := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	check := func(success, failure int) string {
		t.Helper()
		metrics := request("GET", "/metrics", "", 200)
		if !strings.Contains(metrics, "# TYPE storgo_replication_attempts_total counter\n") ||
			strings.Count(metrics, "storgo_replication_attempts_total{") != 2 {
			t.Fatalf("expected two replication counter series:\n%s", metrics)
		}
		for outcome, count := range map[string]int{"success": success, "failure": failure} {
			want := fmt.Sprintf("storgo_replication_attempts_total{outcome=%q} %d\n", outcome, count)
			if !strings.Contains(metrics, want) {
				t.Fatalf("expected %q in metrics:\n%s", want, metrics)
			}
		}
		for _, private := range []string{id, offline, receiver.Addr()} {
			if strings.Contains(metrics, private) || strings.Contains(logs.String(), private) {
				t.Fatalf("metrics or logs leaked %q", private)
			}
		}
		return metrics
	}

	check(0, 0)
	body := fmt.Sprintf(`{"peers":[%q,%q]}`, offline, receiver.Addr())
	request("POST", "/reconcile/"+id, body, 502)
	metrics := check(1, 1)
	if !strings.Contains(metrics, `storgo_http_requests_total{method="POST",route="/reconcile/{id}",status="5xx"} 1`+"\n") {
		t.Fatalf("expected a single failed HTTP request:\n%s", metrics)
	}

	request("POST", "/replicate/"+id+"?peer="+url.QueryEscape(receiver.Addr()), "", 200)
	request("POST", "/replicate/"+id+"?peer="+url.QueryEscape(offline), "", 502)
	request("POST", "/replicate/"+id, "", 400)
	check(2, 2)
}
