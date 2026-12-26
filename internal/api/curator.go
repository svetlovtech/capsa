package api

// The curator's two routes of the admin API: a document confirmed current, and two documents joined. The kind is
// named before the path, as the restore and the versions name it: the mux cannot follow a {path...} wildcard with a
// literal.

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
)

// conceptVersionBody is the body of a confirmation: the version the screen opened, as on every write.
type conceptVersionBody struct {
	ExpectedVersion *int `json:"expected_version"`
}

// conceptMergeBody is the body of a merge: the path kept, and its version as the screen opened it.
type conceptMergeBody struct {
	Keep            string `json:"keep"`
	ExpectedVersion *int   `json:"expected_version"`
}

// verifyConcept confirms the document current: the service writes the `verified` event under who asks — the console's
// login of a session, a bearer's own name — and answers the concept as a put does. The bundle must exist: 404 for an
// unknown one and for one outside the token's restriction. A document confirmed again by the same login the same day
// is the same success, its version as it stands; the refusals are the service's — 403 a token without the admin scope
// and a read_only base, 404 a path that is not there, 409 a version that moved, 400 a version of 0 and a frontmatter
// the guard cannot keep whole.
func (h *Handler) verifyConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req conceptVersionBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	opts, err := expectedVersionOption(req.ExpectedVersion)
	if err != nil {
		respond(w, nil, err)
		return
	}
	v, err := h.svc.ConfirmCurrent(r.Context(), actorToken(r), slug, conceptPath, verifierOf(r), opts...)
	respond(w, v, err)
}

// mergeConcept joins the document at the path — the dropped one — into the one the body keeps: the kept document takes
// its blocks, every link to the dropped path is rewritten and the dropped one is deprecated naming the kept one, as
// memory_merge makes it. The bundle must exist (existingBundle); expected_version is the kept path's. The refusals
// are the service's: 400 a merge that cannot be made as asked — a path named twice, a Task as either side —, 404 a
// path that is not there, 409 a version that moved.
func (h *Handler) mergeConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req conceptMergeBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	opts, err := expectedVersionOption(req.ExpectedVersion)
	if err != nil {
		respond(w, nil, err)
		return
	}
	res, err := h.svc.MergeConcept(r.Context(), actorToken(r), slug, req.Keep, conceptPath, opts...)
	respond(w, res, err)
}

// verifierOf is who confirms a document current, as the event names them: the console's login of a session, a
// bearer's own name.
func verifierOf(r *http.Request) string {
	if sess := bearer.SessionOf(r.Context()); sess != nil {
		return sess.UserLogin
	}
	return adminToken(r).Name
}
