// Package httpapi exposes a node over HTTP on a trusted network.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/node"
	"github.com/rafaelmgr12/storgo/internal/store"
)

const maxUpload = 64 << 20

// NewHandler returns a handler for the supplied node. It provides no
// authentication and must only be exposed to trusted clients.
func NewHandler(n *node.Node) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" && r.Method == http.MethodGet {
			respond(w, http.StatusOK, map[string]string{"status": "ok", "node_id": n.ID})
			return
		}
		if r.URL.Path == "/ready" && r.Method == http.MethodGet {
			if err := n.Ready(); err != nil {
				failure(w, http.StatusServiceUnavailable, "node not ready")
				return
			}
			respond(w, http.StatusOK, map[string]string{"status": "ready"})
			return
		}
		if r.URL.Path == "/objects" && r.Method == http.MethodPost {
			id, err := n.Put(http.MaxBytesReader(w, r.Body, maxUpload))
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
			return
		}
		for _, action := range []string{"objects", "replicate", "fetch", "reconcile"} {
			prefix := "/" + action + "/"
			if !strings.HasPrefix(r.URL.Path, prefix) {
				continue
			}
			id := strings.TrimPrefix(r.URL.Path, prefix)
			if action == "reconcile" && r.Method == http.MethodPost {
				var input struct {
					Peers []string `json:"peers"`
				}
				decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
				if err := decoder.Decode(&input); err != nil || len(input.Peers) == 0 || len(input.Peers) > 32 {
					failure(w, http.StatusBadRequest, "expected 1 to 32 peers")
					return
				}
				if err := n.Reconcile(r.Context(), id, input.Peers); err != nil {
					failure(w, http.StatusBadGateway, "one or more replicas failed")
					return
				}
				respond(w, http.StatusOK, map[string]string{"id": id})
				return
			}
			if action == "objects" && r.Method == http.MethodGet {
				reader, err := n.Get(id)
				if err != nil {
					switch {
					case errors.Is(err, store.ErrInvalidObjectID):
						failure(w, 400, "invalid object ID")
					case errors.Is(err, store.ErrObjectNotFound):
						failure(w, 404, "object not found")
					default:
						failure(w, 500, "could not read object")
					}
					return
				}
				defer reader.Close()
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = io.Copy(w, reader)
				return
			}
			if (action == "replicate" || action == "fetch") && r.Method == http.MethodPost {
				peer := r.URL.Query().Get("peer")
				if peer == "" {
					failure(w, 400, "peer is required")
					return
				}
				var err error
				if action == "replicate" {
					err = n.Replicate(r.Context(), peer, id)
				} else {
					err = n.Fetch(r.Context(), peer, id)
				}
				if err != nil {
					failure(w, http.StatusBadGateway, "peer operation failed")
					return
				}
				respond(w, http.StatusOK, map[string]string{"id": id})
				return
			}
			w.Header().Set("Allow", allowed(action))
			failure(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		failure(w, http.StatusNotFound, "not found")
	})
}

func allowed(action string) string {
	if action == "objects" {
		return http.MethodGet
	}
	return http.MethodPost
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func failure(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}
