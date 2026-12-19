package api

import (
	"net/http"
)

// growth is the documents that grow fastest — the reads of the last closed week against the week before's,
// measured from the record of the weeks —, on the console's door alone, beside the pulse: a read of the console's
// Pulse, answered to a bundle-restricted token with its own bundles' documents, never refused. The answer carries
// identifiers, titles and counters alone, never a text. The clock is the service's: the week a read is written in,
// the pass's and this route's are one clock's.
func (h *Handler) growth(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Growth(r.Context(), adminToken(r), h.svc.Clock())
	respond(w, out, err)
}
