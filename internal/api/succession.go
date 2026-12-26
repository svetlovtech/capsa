package api

// The succession of a concept on the HTTP doors: the walk over superseded_by to what replaces it.

import (
	"net/http"
)

// getSuccession answers the walk over superseded_by from a concept: the steps, and the successor or the stop
// with its names — identifiers, statuses and versions only. A bundle outside the token's restriction, or a
// concept that is not there, answers 404, through the service.
func (h *Handler) getSuccession(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Succession(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"))
	respond(w, out, err)
}
