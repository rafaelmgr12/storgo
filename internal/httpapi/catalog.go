package httpapi

import (
	"errors"
	"net/http"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/store"
)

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
