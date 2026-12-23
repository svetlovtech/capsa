package api

import (
	"encoding/base64"
	"encoding/json"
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

// listConcepts lists a bundle's concepts under a prefix. Asked by reads — a sort, an order, one of the two
// filters or a cursor — it is the listing by reads: one page ordered and filtered as memory_list's is, each
// row with its reads, next_cursor where the next page starts; a cursor of another listing, and an unknown
// sort or order, are 400. Without them it is the whole listing as it was, its rows without their reads.
func (h *Handler) listConcepts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	slug := r.PathValue("slug")
	sort, order := q.Get("sort"), q.Get("order")
	unopened, unshown := q.Get("unopened") == "true", q.Get("unshown") == "true"
	if sort == "" && order == "" && !unopened && !unshown && !q.Has("cursor") {
		out, err := h.svc.ListConcepts(r.Context(), adminToken(r), slug, q.Get("prefix"), q.Get("include_deprecated") == "true")
		if err != nil {
			respond(w, nil, err)
			return
		}
		rows := make([]conceptRow, len(out))
		for i := range out {
			rows[i] = conceptRow{ConceptSummary: out[i]}
		}
		respond(w, conceptListView{Concepts: rows}, nil)
		return
	}
	query, err := service.ReadQueryOf(q.Get("prefix"), sort, order, unopened, unshown, q.Get("include_deprecated") == "true", nil)
	if err != nil {
		respond(w, nil, err)
		return
	}
	after, err := conceptReadsAfter(q.Get("cursor"), query)
	if err != nil {
		respond(w, nil, err)
		return
	}
	page, err := h.svc.ListConceptsByReads(r.Context(), adminToken(r), slug, query, after, httpx.QueryInt(r, "limit", 0))
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := conceptListView{Concepts: make([]conceptRow, len(page.Concepts))}
	for i := range page.Concepts {
		reads := page.Concepts[i].Reads
		view.Concepts[i] = conceptRow{ConceptSummary: page.Concepts[i].ConceptSummary, Reads: &reads}
	}
	if page.Next.Path != "" {
		view.NextCursor = encodeConceptReadsCursor(page.Next, query)
	}
	respond(w, view, nil)
}

// conceptReadsAfter is where a listing by reads starts: the start without a cursor; with one, the row it
// names when it is this listing's own. Another listing's cursor is refused: following it would skip or
// repeat rows.
func conceptReadsAfter(cursor string, q store.ReadQuery) (store.ReadCursor, error) {
	if cursor == "" {
		return store.ReadCursor{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c conceptReadsCursor
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return store.ReadCursor{}, fmt.Errorf("%w: the cursor is not one this route made; start again without it", service.ErrInvalidSort)
	}
	if c.Prefix != q.Prefix || c.Sort != q.Sort || c.Desc != q.Desc || c.Unopened != q.Unopened || c.Unshown != q.Unshown {
		return store.ReadCursor{}, fmt.Errorf("%w: the cursor belongs to another listing (another prefix, sort, order, unopened or unshown); start again without it", service.ErrInvalidSort)
	}
	return c.ReadCursor, nil
}

// encodeConceptReadsCursor is the cursor that continues the listing after the page's last row.
func encodeConceptReadsCursor(next store.ReadCursor, q store.ReadQuery) string {
	raw, _ := json.Marshal(conceptReadsCursor{ReadCursor: next, Prefix: q.Prefix, Sort: q.Sort, Desc: q.Desc, Unopened: q.Unopened, Unshown: q.Unshown})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// getConcept answers one concept with its reads: the GET of one concept on either door is a direct
// read, and its opening is counted. With inspect=true the read is a look, not a use: the reads are
// answered as they stand, no opening is counted and the journal keeps no row. The concept the read
// found is the journal's key, whatever the answer.
func (h *Handler) getConcept(w http.ResponseWriter, r *http.Request) {
	inspect, ok := queryInspect(w, r)
	if !ok {
		return
	}
	if inspect {
		markUnjournaled(r)
	}
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	var out *service.ConceptView
	var err error
	if inspect {
		out, err = h.svc.InspectConcept(r.Context(), adminToken(r), slug, conceptPath)
	} else {
		out, err = h.svc.OpenConcept(r.Context(), adminToken(r), slug, conceptPath)
	}
	readFound(r, out)
	respond(w, out, err)
}

// factsInspect is the three routes under the reader's facts — the chunks and
// the versions of a concept — reading inspect as the concept's GET does
// (queryInspect): absent or false is a read of to-day, and a row of the
// journal; true marks the call unjournaled. The answer is the same either way:
// these routes count no opening and no show. A value refused has its 400
// written, and the handler is at an end (false).
func factsInspect(w http.ResponseWriter, r *http.Request) bool {
	inspect, ok := queryInspect(w, r)
	if ok && inspect {
		markUnjournaled(r)
	}
	return ok
}

// queryInspect reads inspect: absent or false is a read of to-day, true an inspected one — a look, not
// a use. Any other value is refused as a 400 naming the parameter, never its value.
func queryInspect(w http.ResponseWriter, r *http.Request) (inspect, ok bool) {
	v := r.URL.Query().Get(paramInspect)
	if v != "" && v != "true" && v != "false" {
		httpx.WriteError(w, http.StatusBadRequest, "inspect: true or false")
		return false, false
	}
	return v == "true", true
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
		case errors.Is(err, service.ErrNoBundle), errors.Is(err, service.ErrNotFound):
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
// that is not there, answers 404, through the service. While CAPSA_VERSIONS_KEEP
// is set an old version may be gone, and the list is shorter by it. inspect is
// read as the concept's GET reads it (factsInspect): true leaves no row in the
// journal — the facts under the reader are asked inspected with it.
func (h *Handler) listVersions(w http.ResponseWriter, r *http.Request) {
	if !factsInspect(w, r) {
		return
	}
	out, err := h.svc.ConceptVersions(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"),
		max(httpx.QueryInt(r, "before", 0), 0), httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// getVersion answers one version of a concept as it was written. A number
// that is no version answers 404, like a concept that is not there — a version
// the retention deleted while CAPSA_VERSIONS_KEEP was set among them. inspect
// is read as the concept's GET reads it (factsInspect).
func (h *Handler) getVersion(w http.ResponseWriter, r *http.Request) {
	if !factsInspect(w, r) {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		respond(w, nil, fmt.Errorf("%w: version %q", service.ErrNotFound, r.PathValue("n")))
		return
	}
	out, err := h.svc.ConceptVersion(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"), n)
	respond(w, out, err)
}

// listChunks lists a concept's chunks in ordinal order: the place, the
// heading, the size of the text, a hash of it and the state of its vector.
// after is the last ordinal the previous page showed (absent: from the
// first); limit 0 is the default page. inspect is read as the concept's GET
// reads it (factsInspect).
func (h *Handler) listChunks(w http.ResponseWriter, r *http.Request) {
	if !factsInspect(w, r) {
		return
	}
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
