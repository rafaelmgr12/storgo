package httpapi

import (
	"errors"
	"net/http"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/store"
)

func (h *handler) selection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("*")
	if !h.node.Publishing() {
		failure(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodPut+", "+http.MethodDelete)
		return
	}
	if r.ContentLength != 0 {
		failure(w, http.StatusBadRequest, "expected empty body")
		return
	}
	shared := r.Method == http.MethodPut
	err := h.node.SetShared(r.Context(), id, shared)
	switch {
	case err == nil:
		respond(w, http.StatusOK, map[string]bool{"shared": shared})
	case errors.Is(err, store.ErrInvalidObjectID):
		failure(w, http.StatusBadRequest, "invalid object ID")
	case errors.Is(err, store.ErrObjectNotFound):
		failure(w, http.StatusNotFound, "object not found")
	case errors.Is(err, store.ErrIntegrity):
		failure(w, http.StatusConflict, "invalid object content")
	case errors.Is(err, store.ErrInvalidObjectSize):
		failure(w, http.StatusRequestEntityTooLarge, "object too large")
	case errors.Is(err, catalog.ErrUnavailable):
		failure(w, http.StatusServiceUnavailable, "catalog unavailable")
	default:
		failure(w, http.StatusInternalServerError, "could not update selection")
	}
}
