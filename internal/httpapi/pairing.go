package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/rafaelmgr12/storgo/internal/node"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/pairing"
)

const maxPairingBody = 4 << 10

func (h *handler) pairingRoutes(r chi.Router, fixed func(method, path string, handle http.HandlerFunc)) {
	fixed(http.MethodPost, "/pairing/invite", h.invite)
	fixed(http.MethodPost, "/pairing/join", h.join)
	fixed(http.MethodPut, "/pairing/address", h.setAddress)
	fixed(http.MethodGet, "/pairing/devices", h.devices)
	r.HandleFunc("/pairing/devices/*", withID(http.MethodDelete, h.revoke))
}

func (h *handler) invite(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Address string `json:"address"`
	}
	if !readInput(w, r, &input) {
		return
	}
	w.Header().Set("Cache-Control", "no-store") // The reply carries a secret.
	invitation, err := h.node.Invite(r.Context(), input.Address)
	respondPairing(w, invitation, err)
}

func (h *handler) join(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Code string `json:"code"`
	}
	if !readInput(w, r, &input) {
		return
	}
	joined, err := h.node.Join(r.Context(), input.Code)
	respondPairing(w, joined, err)
}

func (h *handler) setAddress(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Address string `json:"address"`
	}
	if !readInput(w, r, &input) {
		return
	}
	respondPairing(w, map[string]string{"status": "ok"}, h.node.SetSourceAddress(r.Context(), input.Address))
}

func (h *handler) devices(w http.ResponseWriter, r *http.Request) {
	devices, err := h.node.Devices(r.Context())
	respondPairing(w, devices, err)
}

func (h *handler) revoke(w http.ResponseWriter, r *http.Request, id string) {
	respondPairing(w, map[string]string{"status": "ok"}, h.node.Revoke(r.Context(), id))
}

func readInput(w http.ResponseWriter, r *http.Request, out any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairingBody))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		failure(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// respondPairing sends fixed texts, because an error can hold an address.
func respondPairing(w http.ResponseWriter, body any, err error) {
	if err == nil {
		respond(w, http.StatusOK, body)
		return
	}
	for _, m := range []struct {
		err    error
		status int
		text   string
	}{
		{node.ErrPairingRole, http.StatusConflict, "the folder sync role of this node does not allow it"},
		{pairing.ErrDevicePresent, http.StatusConflict, "a device is already paired: revoke it first"},
		{pairing.ErrJoined, http.StatusConflict, "already paired with a source: revoke it first"},
		{pairing.ErrNotJoined, http.StatusConflict, "not paired with a source"},
		{peer.ErrPairingRefused, http.StatusConflict, "the source refused the code: ask for a new one"},
		{pairing.ErrCode, http.StatusBadRequest, "invalid pairing code"},
		{pairing.ErrAddress, http.StatusBadRequest, "expected a host and port that the other node can reach"},
		{pairing.ErrNoDevice, http.StatusNotFound, "unknown device"},
	} {
		if errors.Is(err, m.err) {
			failure(w, m.status, m.text)
			return
		}
	}
	failure(w, http.StatusServiceUnavailable, "pairing unavailable")
}
