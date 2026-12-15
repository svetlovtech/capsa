package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The review of a stored bundle: a page of the concepts to look at first — the candidates of six reasons of the
// linter, ranked the rare and the grave first, as memory_health answers them, and after them the seventh,
// source_changed, read from the links and the versions — and the reviewer's mark on a candidate of the seventh.
// Identifiers and figures alone: no title, no description and no line of a body is in an answer, and age_days is a figure.

// A page of a review: absent is 50 candidates, and never more than 100.
const (
	reviewPageSize = 50
	reviewPageMax  = service.ReviewPageMax

	// reviewListQuery names the list of source_changed a page asks for: the candidates the base still asks about, or
	// its reviewed.
	reviewListQuery = "list"

	// reviewMarkBodyMax bounds the body of a mark as any route's body is bounded: the note's path and version,
	// the candidate's digest — 64 hexadecimal characters — and a word. The sources are not sent: the store
	// reads the note's again at the write and compares their digest.
	reviewMarkBodyMax = 4096
)

// reviewView is one page of a bundle's review, with the cursor behind its last candidate when more follow.
type reviewView struct {
	service.ReviewPageOut
	NextCursor string `json:"next_cursor,omitempty"`
}

// reviewMarkedView is the answer of a mark left and of a mark cleared: the note's path, and the mark where one stands.
type reviewMarkedView struct {
	Path    string `json:"path"`
	Version int    `json:"version,omitempty"`
	Mark    string `json:"mark,omitempty"`
}

// A review's cursor is opaque: the base64url of the candidate a page stopped behind — at the place of
// its first reason, for a ranked list is not ordered by the path alone — and of the bundle, the
// reason and the list the page was answered for, so one sent with another is refused rather than
// followed. It is not signed: the service holds the token to its bundles on every call.
type reviewCursor struct {
	Bundle string `json:"b"`
	Reason string `json:"r"`
	List   string `json:"l,omitempty"`
	After  string `json:"after"`
	Place  int    `json:"pl"`
}

// bundleReview answers one page of a stored bundle's review: reason names one of the review's reasons, or
// all — the default —; list names the reviewed of source_changed. The cursor is read first, then the page
// through the service, so a bundle the token may not read is not found.
func (h *Handler) bundleReview(w http.ResponseWriter, r *http.Request) {
	slug, reason, list := r.PathValue("slug"), r.URL.Query().Get("reason"), r.URL.Query().Get(reviewListQuery)
	if reason == "" {
		reason = service.ReviewAll
	}
	// A limit that is supplied and is not a number — a word, a value too large for an int — is refused like
	// one outside 1 to 100: never read as the default, which would answer a page to what the caller did not ask.
	limit := reviewPageSize
	if v := r.URL.Query().Get(paramLimit); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("limit must be from 1 to %d", reviewPageMax))
			return
		}
		limit = n
	}
	if limit == 0 {
		limit = reviewPageSize
	}
	if limit < 1 || limit > reviewPageMax {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("limit must be from 1 to %d", reviewPageMax))
		return
	}
	at, err := reviewAfter(r.URL.Query().Get("cursor"), slug, reason, list)
	if err != nil {
		respond(w, nil, err)
		return
	}
	rev, next, err := h.svc.ReviewPage(r.Context(), adminToken(r), slug, reason, list, at, limit)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := reviewView{ReviewPageOut: *rev}
	if next != nil {
		raw, _ := json.Marshal(reviewCursor{Bundle: slug, Reason: reason, List: list, After: next.After, Place: next.Place})
		view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	respond(w, view, nil)
}

// reviewAfter is where a page of a review starts: nil without a cursor; with one, the candidate it
// names when it is this review's own. Another's is refused: following it would skip or repeat candidates.
func reviewAfter(cursor, slug, reason, list string) (*service.ReviewAfter, error) {
	if cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c reviewCursor
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return nil, fmt.Errorf("%w: the cursor is not one this route made; start again without it", service.ErrInvalidSort)
	}
	if c.Bundle != slug || c.Reason != reason || c.List != list {
		return nil, fmt.Errorf("%w: the cursor belongs to another review (another bundle, reason or list); start again without it", service.ErrInvalidSort)
	}
	return &service.ReviewAfter{Place: c.Place, After: c.After}, nil
}

// markReview leaves a reviewer's mark on one candidate of source_changed: the body is the note's path and
// version, the digest of its changed sources as the page carried it, and the word — confirmed, or dismissed. A
// revision that moved since the page was read is 409 and nothing is written.
func (h *Handler) markReview(w http.ResponseWriter, r *http.Request) {
	var body service.ReviewMarkRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, reviewMarkBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, `the body is {"path": <the note's path>, "version": <its version>, "digest": <the candidate's digest, 64 hexadecimal characters>, "mark": "confirmed" or "dismissed"}`)
		return
	}
	// One value, and nothing after it but whitespace, within the bound: a second value, or a body longer than
	// the bound, is refused — the bound is the whole body's, and the decoder reads one value alone.
	if _, err := dec.Token(); err != io.EOF {
		httpx.WriteError(w, http.StatusBadRequest, "the body is one JSON object; nothing follows it")
		return
	}
	slug := r.PathValue("slug")
	if err := h.svc.MarkReview(r.Context(), adminToken(r), slug, body); err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, reviewMarkedView{Path: body.Path, Version: body.Version, Mark: body.Mark})
}

// unmarkReview clears the mark on the note the query's path names; a mark that stands in no row is 404, and a
// path that is absent is 400 — once the bundle is found: a bundle the token may not read answers 404, whatever
// the query names.
func (h *Handler) unmarkReview(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if err := h.svc.UnmarkReview(r.Context(), adminToken(r), r.PathValue("slug"), path); err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, reviewMarkedView{Path: path})
}
