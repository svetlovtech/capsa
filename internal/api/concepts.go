package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The concept routes of the admin API: the listing, a concept's file, its
// versions, its chunks and the lease on a task — read through the service,
// so a bundle the token may not read answers 404 like an unknown one.

// leaseView is the lease route's answer: the fact, or null for none.
type leaseView struct {
	Lease *service.LeaseFact `json:"lease"`
}

func (h *Handler) listConcepts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := h.svc.ListConceptUse(r.Context(), adminToken(r), r.PathValue("slug"), q.Get("prefix"), q.Get("include_deprecated") == "true",
		service.UseQuery{Sort: q.Get("sort"), Order: q.Get("order"), Unread: q.Get("unread") == "true", Unopened: q.Get("unopened") == "true"})
	respond(w, conceptListView{Concepts: out}, err)
}

// getConcept is a direct read: the concept's file and its reads, the figure of direct reads grown by one.
func (h *Handler) getConcept(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ReadConcept(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"))
	respond(w, withReads(out), err)
}

// putConcept stores a concept's whole file, the way the console's editor
// does. The bundle must exist: memory_store would create it on first use, but
// here bundles are made through POST /bundles, which audits. expected_version,
// when sent, is the version the editor opened: a concept that changed since
// (or, with 0, one that exists already) answers 409 and is left alone. The
// check is a read before the write, not an atomic compare-and-set: it catches
// a stale editor, not a write that lands between the two.
func (h *Handler) putConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req conceptPutBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	tok := adminToken(r)
	if req.ExpectedVersion != nil {
		current, err := h.svc.GetConcept(r.Context(), tok, slug, conceptPath)
		switch {
		case errors.Is(err, service.ErrNoBundle), errors.Is(err, store.ErrNotFound):
			if *req.ExpectedVersion != 0 {
				httpx.WriteError(w, http.StatusConflict, fmt.Sprintf("concept %s does not exist; the editor expected version %d", conceptPath, *req.ExpectedVersion))
				return
			}
		case err != nil:
			respond(w, nil, err)
			return
		case current.Version != *req.ExpectedVersion:
			httpx.WriteError(w, http.StatusConflict, fmt.Sprintf("concept %s is at version %d; the editor opened version %d", conceptPath, current.Version, *req.ExpectedVersion))
			return
		}
	}
	// The service audits and signs under the token's name; through the admin
	// API that is "admin:<name>", like every other write here.
	v, created, err := h.svc.PutConcept(r.Context(), actorToken(r), slug, conceptPath, req.Content)
	if err != nil {
		respond(w, nil, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, conceptPutView{
		Bundle: v.Bundle, Path: v.Path, Version: v.Version, Created: created,
		Status: v.Status, TrustTier: v.TrustTier,
	})
}

// listVersions lists a concept's versions, newest first: the number, the
// actor, the time and the size of each, never the content — one version is
// getVersion. before is the lowest version the last page showed; limit 0 is
// the default page. A bundle outside the token's restriction, or a concept
// that is not there, answers 404, through the service.
func (h *Handler) listVersions(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ConceptVersions(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"),
		max(httpx.QueryInt(r, "before", 0), 0), httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// getVersion answers one version of a concept as it was written. A number
// that is no version answers 404, like a concept that is not there.
func (h *Handler) getVersion(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		respond(w, nil, fmt.Errorf("%w: version %q", store.ErrNotFound, r.PathValue("n")))
		return
	}
	out, err := h.svc.ConceptVersion(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"), n)
	respond(w, out, err)
}

// listChunks lists a concept's chunks in ordinal order: the place, the
// heading, the size of the text, a hash of it and the state of its vector.
// after is the last ordinal the previous page showed (absent: from the
// first); limit 0 is the default page.
func (h *Handler) listChunks(w http.ResponseWriter, r *http.Request) {
	after := -1
	if r.URL.Query().Has("after") {
		after = httpx.QueryInt(r, "after", -1)
	}
	out, err := h.svc.ConceptChunks(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"),
		after, httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// getLease answers the lease on a task as data: the holder's name, since
// when, until when, and whether it still runs — {"lease": null} when none
// sits on it. A concept that is not a task answers 404. Never the token's
// id: the audit's rule for a lease is the answer's.
func (h *Handler) getLease(w http.ResponseWriter, r *http.Request) {
	fact, err := h.svc.ConceptLease(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"))
	respond(w, leaseView{Lease: fact}, err)
}
