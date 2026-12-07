package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// Lint and tasks: the other transport over the same service. The
// MCP tools are the contract; these routes answer the same shapes, so the
// console and a script see what an agent sees. A read goes to the service,
// which answers a bundle the token may not read as not found; a write does
// not create a bundle (POST /bundles does), is refused with 403 for a
// foreign one, and runs under "admin:<token name>".

// lintFixView is the report after the run and what it changed (or would).
type lintFixView struct {
	service.LintReport
	Fixes []service.FixedConcept `json:"fixes"`
}

func (h *Handler) lintBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.LintBundle(r.Context(), adminToken(r), slug, okf.LintOptions{})
	respond(w, out, err)
}

// lintFix applies the safe fixes of a stored bundle: a dry run unless the
// body says apply, which stores a new version of each fixed concept.
func (h *Handler) lintFix(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req lintFixBody
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return
		}
	}
	report, fixed, err := h.svc.FixBundle(r.Context(), actorToken(r), slug, req.Apply)
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, lintFixView{LintReport: *report, Fixes: fixed}, nil)
}
