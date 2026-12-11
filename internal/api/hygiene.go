package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/service"
)

// hygieneView is where the mess of a stored bundle is: the counts of the
// whole bundle and by folder, by type and by writer.
type hygieneView struct {
	service.Hygiene
}

// bundleHygiene summarizes the hygiene of a stored bundle: one lint, read
// through the service, so a bundle the token may not read is not found.
func (h *Handler) bundleHygiene(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Hygiene(r.Context(), adminToken(r), r.PathValue("slug"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, hygieneView{Hygiene: *out}, nil)
}
