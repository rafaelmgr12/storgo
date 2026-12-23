// Package httpapi exposes a node over HTTP on a trusted network.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/node"
	"github.com/rafaelmgr12/storgo/internal/store"
)

const maxUpload = 64 << 20

type handler struct {
	node *node.Node
}

// NewHandler returns a handler for the supplied node. It provides no
// authentication and must only be exposed to trusted clients.
func NewHandler(n *node.Node) http.Handler {
	return &handler{node: n}
}

// matchRoute also supplies bounded route names for logs and metrics.
// Keep object IDs separate from those names, even for invalid paths.
func matchRoute(path string) (route, id string) {
	switch path {
	case "/health", "/ready", "/metrics", "/objects":
		return path, ""
	}
	for _, prefix := range []string{"/catalog/", "/objects/", "/replicate/", "/fetch/", "/reconcile/"} {
		if id, ok := strings.CutPrefix(path, prefix); ok {
			return prefix + "{id}", id
		}
	}
	return "other", ""
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, id := matchRoute(r.URL.Path)
	if route == "/catalog/{id}" {
		h.selection(w, r, id)
		return
	}
	switch r.Method + " " + route {
	case "GET /health":
		respond(w, http.StatusOK, map[string]string{"status": "ok", "node_id": h.node.ID})
	case "GET /ready":
		h.ready(w)
	case "POST /objects":
		h.put(w, r)
	case "GET /objects/{id}":
		h.get(w, id)
	case "POST /replicate/{id}":
		transfer(w, r, id, h.node.Replicate)
	case "POST /fetch/{id}":
		transfer(w, r, id, h.node.Fetch)
	case "POST /reconcile/{id}":
		h.reconcile(w, r, id)
	default:
		switch route {
		case "/objects/{id}":
			methodNotAllowed(w, http.MethodGet)
		case "/replicate/{id}", "/fetch/{id}", "/reconcile/{id}":
			methodNotAllowed(w, http.MethodPost)
		default:
			failure(w, http.StatusNotFound, "not found")
		}
	}
}

func (h *handler) ready(w http.ResponseWriter) {
	if err := h.node.Ready(); err != nil {
		failure(w, http.StatusServiceUnavailable, "node not ready")
		return
	}
	respond(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *handler) put(w http.ResponseWriter, r *http.Request) {
	id, err := h.node.Put(http.MaxBytesReader(w, r.Body, maxUpload))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			failure(w, http.StatusRequestEntityTooLarge, "object too large")
			return
		}
		failure(w, http.StatusInternalServerError, "could not store object")
		return
	}
	respond(w, http.StatusCreated, map[string]string{"id": id})
}

func (h *handler) get(w http.ResponseWriter, id string) {
	reader, err := h.node.Get(id)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidObjectID):
			failure(w, http.StatusBadRequest, "invalid object ID")
		case errors.Is(err, store.ErrObjectNotFound):
			failure(w, http.StatusNotFound, "object not found")
		default:
			failure(w, http.StatusInternalServerError, "could not read object")
		}
		return
	}
	defer reader.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, reader)
}

func transfer(w http.ResponseWriter, r *http.Request, id string, op func(context.Context, string, string) error) {
	peer := r.URL.Query().Get("peer")
	if peer == "" {
		failure(w, http.StatusBadRequest, "peer is required")
		return
	}
	if err := op(r.Context(), peer, id); err != nil {
		failure(w, http.StatusBadGateway, "peer operation failed")
		return
	}
	respond(w, http.StatusOK, map[string]string{"id": id})
}

func (h *handler) reconcile(w http.ResponseWriter, r *http.Request, id string) {
	var input struct {
		Peers []string `json:"peers"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := decoder.Decode(&input); err != nil || len(input.Peers) == 0 || len(input.Peers) > 32 {
		failure(w, http.StatusBadRequest, "expected 1 to 32 peers")
		return
	}
	if err := h.node.Reconcile(r.Context(), id, input.Peers); err != nil {
		failure(w, http.StatusBadGateway, "one or more replicas failed")
		return
	}
	respond(w, http.StatusOK, map[string]string{"id": id})
}

func methodNotAllowed(w http.ResponseWriter, method string) {
	w.Header().Set("Allow", method)
	failure(w, http.StatusMethodNotAllowed, "method not allowed")
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func failure(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}

func (h *handler) selection(w http.ResponseWriter, r *http.Request, id string) {
	if !h.node.Publishing() {
		failure(w, 404, "not found")
		return
	}
	if r.Method != "PUT" && r.Method != "DELETE" {
		methodNotAllowed(w, "PUT, DELETE")
		return
	}
	if r.ContentLength != 0 {
		failure(w, 400, "expected empty body")
		return
	}
	shared := r.Method == "PUT"
	err := h.node.SetShared(r.Context(), id, shared)
	switch {
	case err == nil:
		respond(w, 200, map[string]bool{"shared": shared})
	case errors.Is(err, store.ErrInvalidObjectID):
		failure(w, 400, "invalid object ID")
	case errors.Is(err, store.ErrObjectNotFound):
		failure(w, 404, "object not found")
	case errors.Is(err, store.ErrIntegrity):
		failure(w, 409, "invalid object content")
	case errors.Is(err, store.ErrInvalidObjectSize):
		failure(w, 413, "object too large")
	case errors.Is(err, catalog.ErrUnavailable):
		failure(w, 503, "catalog unavailable")
	default:
		failure(w, 500, "could not update selection")
	}
}
