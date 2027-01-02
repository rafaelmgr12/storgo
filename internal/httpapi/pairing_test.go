//go:build linux || darwin

package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/rafaelmgr12/storgo/internal/node"
)

// pairedAPI is a node in paired mode and its API.
type pairedAPI struct {
	http.Handler
	t    *testing.T
	node *node.Node
}

func newPairedAPI(t *testing.T, opts node.Options, logs *bytes.Buffer) *pairedAPI {
	t.Helper()
	opts.Paired = true
	n := startFolderNode(t, t.TempDir(), opts)
	return &pairedAPI{NewObservedHandler(n, slog.New(slog.NewJSONHandler(logs, nil))), t, n}
}

func (p *pairedAPI) send(method, path, body string) *httptest.ResponseRecorder {
	p.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+readToken(p.t, p.node.TokenFile()))
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

func (p *pairedAPI) want(method, path, body string, status int, text string) []byte {
	p.t.Helper()
	w := p.send(method, path, body)
	if w.Code != status || !strings.Contains(w.Body.String(), text) {
		p.t.Errorf("%s %s = %d %s, want %d with %q", method, path, w.Code, w.Body, status, text)
	}
	return w.Body.Bytes()
}

func TestPairingRoutes(t *testing.T) {
	var logs bytes.Buffer
	a := newPairedAPI(t, node.Options{SyncSource: t.TempDir()}, &logs)
	b := newPairedAPI(t, node.Options{SyncDest: t.TempDir()}, &logs)
	const post, put, get, del = http.MethodPost, http.MethodPut, http.MethodGet, http.MethodDelete

	b.want(post, "/pairing/invite", "{}", 409, "role")
	a.want(post, "/pairing/join", `{"code":"x"}`, 409, "role")
	a.want(put, "/pairing/address", `{"address":"a:1"}`, 409, "role")
	b.want(put, "/pairing/address", `{"address":"a:1"}`, 409, "not paired")
	for _, body := range []string{"", "[]", `{"other":1}`, `{"address":"` + strings.Repeat("a", maxPairingBody) + `"}`} {
		a.want(post, "/pairing/invite", body, 400, "invalid JSON body")
	}
	a.want(post, "/pairing/invite", `{"address":"0.0.0.0:9000"}`, 400, "can reach")
	b.want(post, "/pairing/join", `{"code":"secret-text"}`, 400, "invalid pairing code")

	w := a.send(post, "/pairing/invite", "{}")
	var invitation node.Invitation
	if err := json.Unmarshal(w.Body.Bytes(), &invitation); err != nil || w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("invite = %d %s, %v, want a reply that nobody caches", w.Code, w.Body, err)
	}
	var joined node.Joined
	if err := json.Unmarshal(b.want(post, "/pairing/join", `{"code":"`+invitation.Code+`"}`, 200, "paired"), &joined); err != nil {
		t.Fatal(err)
	}
	a.want(get, "/pairing/devices", "", 200, joined.DeviceID)
	b.want(get, "/pairing/devices", "", 200, invitation.DeviceID)
	a.want(post, "/pairing/invite", "{}", 409, "revoke it first")
	b.want(post, "/pairing/join", `{"code":"`+invitation.Code+`"}`, 409, "revoke it first")
	b.want(put, "/pairing/address", `{"address":"secret-host"}`, 400, "can reach")
	b.want(put, "/pairing/address", `{"address":"`+a.node.Addr()+`"}`, 200, "ok")
	a.want(del, "/pairing/devices/secret-id", "", 404, "unknown device")
	a.want(post, "/pairing/devices/"+joined.DeviceID, "", 405, "")
	for range 2 {
		a.want(del, "/pairing/devices/"+joined.DeviceID, "", 200, "ok")
	}
	b.want(del, "/pairing/devices/"+invitation.DeviceID, "", 200, "ok")
	b.want(post, "/pairing/join", `{"code":"`+invitation.Code+`"}`, 409, "refused")

	if err := a.node.Close(); err != nil {
		t.Fatal(err)
	}
	a.want(get, "/pairing/devices", "", 503, "pairing unavailable")
	metrics := string(b.want(get, "/metrics", "", 200, `route="/pairing/devices/{id}"`))
	for _, secret := range []string{"secret", invitation.Code, invitation.DeviceID, joined.DeviceID, a.node.ID, b.node.ID, a.node.Addr(), readToken(t, a.node.TokenFile())} {
		if strings.Contains(logs.String(), secret) || strings.Contains(metrics, secret) {
			t.Errorf("request logs or metrics contain %q", secret)
		}
	}
}

func TestRoutesOfEachMode(t *testing.T) {
	id := strings.Repeat("a", 64)
	pairing := []string{"/pairing/invite", "/pairing/join", "/pairing/address", "/pairing/devices", "/pairing/devices/" + id}
	direct := []string{"/replicate/" + id + "?peer=a:1", "/fetch/" + id + "?peer=a:1", "/reconcile/" + id}
	methods := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}
	open := NewHandler(startFolderNode(t, t.TempDir(), node.Options{}))
	paired := newPairedAPI(t, node.Options{SyncSource: t.TempDir()}, new(bytes.Buffer))
	for _, method := range methods {
		for _, path := range pairing {
			if w := send(open, method, path, ""); w.Code != http.StatusNotFound {
				t.Errorf("open mode: %s %s = %d, want 404", method, path, w.Code)
			}
		}
		for _, path := range direct {
			paired.want(method, path, "", 404, "not found")
		}
	}
	routes := 0
	err := chi.Walk(paired.Handler.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes++
		w := send(paired, method, strings.Replace(route, "*", id, 1), "")
		if open := route == "/health" || route == "/ready"; (w.Code == http.StatusUnauthorized) == open {
			t.Errorf("paired mode: %s %s without a token = %d", method, route, w.Code)
		}
		return nil
	})
	if err != nil || routes < 10 {
		t.Errorf("walked %d routes, %v", routes, err)
	}
}
