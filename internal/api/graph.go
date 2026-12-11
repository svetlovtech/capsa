package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// bundleGraph answers the map of a bundle — its concepts as stars and its
// links as lines — in one read, cut to the limit (0: the default page, at
// most the largest) and saying how many it left out. Asked with near=1, the
// same read answers the near edges the configured identity made between two
// stars the map draws, and how many of them wait for the pass. The view reads
// it once; nothing here calls a model.
func (h *Handler) bundleGraph(w http.ResponseWriter, r *http.Request) {
	opts := service.GraphOptions{
		Limit: httpx.QueryInt(r, "limit", 0),
		Near:  r.URL.Query().Get("near") == "1",
	}
	out, err := h.svc.Graph(r.Context(), adminToken(r), r.PathValue("slug"), opts)
	respond(w, out, err)
}
