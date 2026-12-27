package api

import (
	"net/http"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// pulseView is the pulse's answer: a window of the change feed by day and of the query log by weekday and hour.
type pulseView struct {
	Changes *service.ChangeDays `json:"changes"`
	Queries *service.QueryHours `json:"queries"`
}

// pulse answers the counts the console's pulse draws when its two listings
// do not hold the rows: a window of the change feed by day and of the query
// log by weekday and hour. Identifiers and counters only, inside the list of
// bundles the token may read. A bundle-restricted admin token is answered
// here, with its own bundles' counts, never refused.
func (h *Handler) pulse(w http.ResponseWriter, r *http.Request) {
	tok := adminToken(r)
	days := httpx.QueryInt(r, "days", 0)
	// One clock for both counts: a request that crosses midnight counts one
	// window, not the changes of one day and the searches of the next.
	now := time.Now()
	changes, err := h.svc.ChangesByDay(r.Context(), tok, days, now)
	if err != nil {
		respond(w, nil, err)
		return
	}
	queries, err := h.svc.QueriesByHour(r.Context(), tok, days, now)
	respond(w, pulseView{Changes: changes, Queries: queries}, err)
}
