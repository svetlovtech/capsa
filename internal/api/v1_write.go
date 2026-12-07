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

// The three writes of /api/v1 that MCP has and the admin API has not: an
// episode remembered, a section edited, a concept deprecated. Their bodies
// are the memory tools' inputs without the bundle — the bundle is the
// path's — and a field means here what it means there. Each is behind the
// write scope; the bundle must exist (404) and one outside a restricted
// token's list is refused (403); the write is audited as api:<token name>.
// The service writes the audit row in the request of the write itself: the
// handler adds nothing.

// The query parameters of the deprecation: a body on DELETE has no defined
// semantics and some clients drop it.
const (
	keySupersededBy   = "superseded_by"
	keyExpectedNumber = "expected_version"
)

// rememberBody is the body of a remember: memory_remember's text.
type rememberBody struct {
	Text string `json:"text"`
}

// rememberView is the remember's answer, 201: the id of the episode
// appended to the bundle's log — waiting for an agent, not for a write.
type rememberView struct {
	EpisodeID int64 `json:"episode_id"`
}

// conceptPatchBody is the body of an edit: memory_edit's arguments without
// the bundle and the path. One section is replaced (content), appended
// (append and content), deleted (delete) or renamed (rename) — one
// operation at a time: the service refuses the rest (400). expected_version
// is as on a put: absent is no check, 0 creates only, n must match (409
// otherwise).
type conceptPatchBody struct {
	Section         string  `json:"section"`
	Content         string  `json:"content"`
	Append          bool    `json:"append"`
	Delete          bool    `json:"delete"`
	Rename          string  `json:"rename"`
	ExpectedVersion *int    `json:"expected_version"`
	DerivedFrom     []int64 `json:"derived_from"`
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

// remember appends an episode to the bundle's log, as memory_remember
// does: 201 with its id. The bundle must exist (404) — memory_remember
// would create it on first use; here bundles are made through the admin
// API, which audits — and one outside a restricted token's list is refused
// (403).
func (h *Handler) remember(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req rememberBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	id, err := h.svc.Remember(r.Context(), actorToken(r), slug, req.Text)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, rememberView{EpisodeID: id})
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
	opts = append(opts, service.DerivedFrom(req.DerivedFrom))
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

// deprecateConcept marks a concept deprecated, as memory_deprecate does,
// and answers it: the concept stays, readable. superseded_by and
// expected_version are query parameters — a body on DELETE has no defined
// semantics and some clients drop it. expected_version means what it means
// everywhere but cannot be 0: a deprecation needs a stored version (400).
func (h *Handler) deprecateConcept(w http.ResponseWriter, r *http.Request) {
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
	v, err := h.svc.DeprecateConcept(r.Context(), actorToken(r), slug, conceptPath, r.URL.Query().Get(keySupersededBy), opts...)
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
