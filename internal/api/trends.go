package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// trends is each number of Home beside last week's, on the admin API alone: a route of the whole installation — a
// bundle-restricted token is refused before anything is read. days bounds the two windows (1 to 31, as the misses
// bound theirs; absent, seven). A number whose last week the store cannot answer is absent with a why; the
// answer carries counts and instants alone, never a text.
func (h *Handler) trends(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.Trends(r.Context(), adminToken(r), httpx.QueryInt(r, "days", 0))
	respond(w, out, err)
}
