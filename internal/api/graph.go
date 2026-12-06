package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// bundleGraph answers the map of a bundle — its concepts as stars and its
// links as lines — in one read, cut to the limit (0: the default page, at
// most the largest) and saying how many it left out. The view reads it once;
// nothing here calls a model.
func (h *Handler) bundleGraph(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.Graph(r.Context(), adminToken(r), slug, service.GraphOptions{Limit: httpx.QueryInt(r, "limit", 0)})
	respond(w, out, err)
}
