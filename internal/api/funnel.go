package api

import (
	"net/http"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// funnel answers a bundle's consolidation queue counted for the console: the
// waiting episodes by age with when the oldest happened, and what came out
// of the queue over the window — the episodes the marks took out, by outcome
// and by day. Identifiers and counters only — no episode's text — and no
// model is called. A bundle the token may not read answers 404, through the
// service, like an unknown one. days 0 is the default window.
func (h *Handler) funnel(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.QueueFunnel(r.Context(), adminToken(r), r.PathValue("slug"), httpx.QueryInt(r, "days", 0), time.Now())
	respond(w, out, err)
}
