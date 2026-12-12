package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// queryMisses is what the agents asked and did not find, on both doors: the words whose newest ask in the
// window found nothing or found weakly, the empty first. days bounds the window and limit the page; bundle
// narrows both to one base the caller may read, and absent is every base the caller's reach holds — the
// restriction is the statement's filter, never a branch that resolves a name, so a base outside a token's
// list is in neither the rows nor the counts. Weak is the search's own signal on the row. The query text is
// in the answer; it never reaches a log line.
func (h *Handler) queryMisses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := h.svc.QueryMisses(r.Context(), adminToken(r), httpx.QueryInt(r, "days", 0), q.Get(keyBundle), q.Get("cursor"),
		httpx.QueryInt(r, paramLimit, 0))
	respond(w, out, err)
}
