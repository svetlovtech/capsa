package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// recent is the documents first written over the last days, on the admin API alone: a route of the whole
// installation — a bundle-restricted token is refused before anything is read. days bounds the window (1 to 31,
// as the misses bound theirs; absent, seven). A row carries a title, a path and a day, never a body, and the
// text reaches no log line.
func (h *Handler) recent(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.Recent(r.Context(), adminToken(r), httpx.QueryInt(r, "days", 0))
	respond(w, out, err)
}
