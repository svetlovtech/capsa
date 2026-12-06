package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// pulse answers the counts the console's pulse draws when its two listings
// do not hold the rows: a window of the change feed by day and of the query
// log by weekday and hour. Identifiers and counters only — no path, no
// query's text — inside the list of bundles the token may read. Unlike the
// two listings, a bundle-restricted admin token is answered here, with its
// own bundles' counts, never refused. days 0 is the default window. Nothing
// here calls a model.
func (h *Handler) pulse(w http.ResponseWriter, r *http.Request) {
	tok := adminToken(r)
	days := httpx.QueryInt(r, "days", 0)
	changes, err := h.svc.ChangesByDay(r.Context(), tok, days)
	if err != nil {
		respond(w, nil, err)
		return
	}
	queries, err := h.svc.QueriesByHour(r.Context(), tok, days)
	respond(w, map[string]any{"changes": changes, "queries": queries}, err)
}
