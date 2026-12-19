package api

import (
	"net/http"
	"time"
)

// freshness is the documents' freshness — how many of them stand past their stale_after, and how many carry one
// that could not be read —, on the console's door alone, beside the pulse: a read of the console's Pulse, answered
// to a bundle-restricted token with its own bundles' counts, never refused. One clock stands over every count.
// The answer carries identifiers and counters alone, never a text.
func (h *Handler) freshness(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Freshness(r.Context(), adminToken(r), time.Now())
	respond(w, out, err)
}
