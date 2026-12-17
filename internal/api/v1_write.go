package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The two writes of /api/v1 that MCP has and the admin API has not: a
// section edited, a concept deprecated. Their bodies are the memory tools'
// inputs without the bundle — the bundle is the path's — and a field means
// here what it means there. Each is behind the write scope; the bundle must
// exist (404), and one outside a restricted token's list answers the same;
// the write is audited as api:<token name>. The service writes the audit
// row in the request of the write itself: the handler adds nothing.

// The query parameters of the deprecation: a body on DELETE has no defined
// semantics and some clients drop it.
const (
	keySupersededBy   = "superseded_by"
	keyExpectedNumber = "expected_version"
)

// conceptPatchBody is the body of an edit: memory_edit's arguments without
// the bundle and the path. One section is replaced (content), appended
// (append and content), deleted (delete) or renamed (rename) — one
// operation at a time: the service refuses the rest (400). expected_version
// is as on a put: absent is no check, 0 creates only, n must match (409
// otherwise).
type conceptPatchBody struct {
	Section         string `json:"section"`
	Content         string `json:"content"`
	Append          bool   `json:"append"`
	Delete          bool   `json:"delete"`
	Rename          string `json:"rename"`
	ExpectedVersion *int   `json:"expected_version"`
}

// conceptEditView is the edit's answer: the concept as a put leaves it —
// created has no place, an edit creates nothing — and whether it changed,
// and what was done.
type conceptEditView struct {
	Bundle    string `json:"bundle"`
	Path      string `json:"path"`
	Version   int    `json:"version"`
	Status    string `json:"status"`
	TrustTier string `json:"trust_tier"`
	Changed   bool   `json:"changed"`
	Op        string `json:"op"`
}

// editConcept replaces, appends, deletes or renames one section of a
// concept, as memory_edit does, and answers the concept as the edit left
// it. The service refuses what the document cannot — two operations at
// once (400), a heading the body does not have (404), a task's body (400).
func (h *Handler) editConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req conceptPatchBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	opts, err := expectedVersionOption(req.ExpectedVersion)
	if err != nil {
		respond(w, nil, err)
		return
	}
	v, _, err := h.svc.EditConcept(r.Context(), actorToken(r), slug, conceptPath, &service.Edit{
		Section: req.Section, Content: req.Content, Append: req.Append, Delete: req.Delete, Rename: req.Rename,
	}, opts...)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conceptEditView{
		Bundle: v.Bundle, Path: v.Path, Version: v.Version, Status: v.Status, TrustTier: v.TrustTier,
		Changed: v.Changed, Op: editOperation(&req),
	})
}

// deleteConcept is the route's two meanings. With superseded_by the concept is deprecated, as
// memory_deprecate does, and answered: the concept stays, readable. Without the parameter it goes to the
// trash — hidden from every read, restorable — and the answer is 204: nothing of it is shown. superseded_by
// and expected_version are query parameters — a body on DELETE has no defined semantics and some clients
// drop it. expected_version means what it means everywhere but cannot be 0: the route needs a stored
// version (400).
func (h *Handler) deleteConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	expected, err := queryExpectedVersion(r.URL.Query())
	if err != nil {
		respond(w, nil, err)
		return
	}
	opts, err := expectedVersionOption(expected)
	if err != nil {
		respond(w, nil, err)
		return
	}
	if r.URL.Query().Has(keySupersededBy) {
		v, err := h.svc.DeprecateConcept(r.Context(), actorToken(r), slug, conceptPath, r.URL.Query().Get(keySupersededBy), opts...)
		respond(w, v, err)
		return
	}
	if err := h.svc.TrashConcept(r.Context(), actorToken(r), slug, conceptPath, opts...); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// restoreConcept brings a concept back from the trash and answers it as it
// stands: live again, its version grown by one. The base is a stored one —
// the restore creates none — and the token's restriction holds on it as on
// every write. A path not in the trash is 404, as an unknown one; a path
// that is live is 409.
func (h *Handler) restoreConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	v, err := h.svc.RestoreConcept(r.Context(), actorToken(r), slug, conceptPath)
	respond(w, v, err)
}

// expectedVersionOption is a write's expected_version in the service's
// terms: absent is no check, 0 creates only, n must be the stored version;
// a negative one is refused as invalid.
func expectedVersionOption(expected *int) ([]service.WriteOption, error) {
	switch {
	case expected == nil:
		return nil, nil
	case *expected < 0:
		return nil, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", service.ErrInvalidVersion, *expected)
	case *expected == 0:
		return []service.WriteOption{service.MustNotExist()}, nil
	}
	return []service.WriteOption{service.ExpectVersion(*expected)}, nil
}

// queryExpectedVersion reads expected_version from a query: nil when
// absent, and an invalid version when it is there and is not a whole number.
func queryExpectedVersion(q url.Values) (*int, error) {
	if !q.Has(keyExpectedNumber) {
		return nil, nil
	}
	n, err := strconv.Atoi(q.Get(keyExpectedNumber))
	if err != nil {
		return nil, fmt.Errorf("%w: %q; 0 creates only, a stored version is 1 or more", service.ErrInvalidVersion, q.Get(keyExpectedNumber))
	}
	return &n, nil
}

// editOperation names what the edit did, for the answer: an append, a
// delete, a rename — and a replace, which carries no flag of its own.
func editOperation(in *conceptPatchBody) string {
	switch {
	case in.Append:
		return "append"
	case in.Delete:
		return "delete"
	case notBlank(in.Rename):
		return "rename"
	default:
		return "replace"
	}
}

// notBlank says whether a string says something: not empty, not spaces only.
func notBlank(s string) bool { return strings.TrimSpace(s) != "" }
