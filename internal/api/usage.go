package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
)

// usage answers what the providers were asked — the embeddings endpoint and the reranker — over `days` days,
// today in UTC included: a row a day, role, kind, model and host, the sums per role and kind, and the dollars at
// the operator's prices where they are set. Whole-installation data: 403 to a bundle-restricted token. `days`
// is 1 to 366, 30 when absent; anything else is 400.
func (h *Handler) usage(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	days, err := usageDays(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.Usage(r.Context(), days, time.Now())
	respond(w, out, err)
}

// usageDays reads `days`: absent is the default, a word is refused here, and a number out of range by the service.
func usageDays(r *http.Request) (int, error) {
	v := r.URL.Query().Get("days")
	if v == "" {
		return service.DefaultUsageDays, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%w: days %q", service.ErrInvalidUsageDays, v)
	}
	return n, nil
}
