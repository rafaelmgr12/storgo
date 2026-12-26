package httpapi

import (
	"errors"
	"net/http"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/node"
	"github.com/rafaelmgr12/storgo/internal/store"
)

func (h *handler) syncStatus(w http.ResponseWriter, r *http.Request) {
	st, err := h.node.SyncStatus(r.Context(), r.URL.Query().Get("after"))
	switch {
	case err == nil:
		respond(w, http.StatusOK, st)
	case errors.Is(err, node.ErrNoFolder):
		failure(w, http.StatusNotFound, "not found")
	case errors.Is(err, folder.ErrInvalidCursor):
		failure(w, http.StatusBadRequest, "invalid cursor")
	default:
		failure(w, http.StatusServiceUnavailable, "folder status unavailable")
	}
}

func (h *handler) syncAccept(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("*")
	switch {
	case !h.node.ReceivesFolder():
		failure(w, http.StatusNotFound, "not found")
		return
	case r.Method != http.MethodPut:
		methodNotAllowed(w, http.MethodPut)
		return
	case r.ContentLength != 0:
		failure(w, http.StatusBadRequest, "expected empty body")
		return
	case !store.ValidObjectID(id):
		failure(w, http.StatusBadRequest, "invalid folder ID")
		return
	}
	switch err := h.node.AcceptFolder(r.Context(), id); {
	case err == nil:
		respond(w, http.StatusOK, map[string]string{"folder_id": id})
	case errors.Is(err, folder.ErrFolderNotSeen):
		failure(w, http.StatusConflict, "the source did not offer this folder ID")
	default:
		failure(w, http.StatusServiceUnavailable, "folder status unavailable")
	}
}
