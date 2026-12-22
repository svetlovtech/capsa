package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// hygieneView is where the mess of a stored bundle is: the counts of the
// whole bundle and by folder, by type and by writer.
type hygieneView struct {
	service.Hygiene
}

// bundleHygiene summarizes the hygiene of a stored bundle: one lint, read
// through the service, so a bundle the token may not read is not found.
func (h *Handler) bundleHygiene(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Hygiene(r.Context(), adminToken(r), r.PathValue("slug"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, hygieneView{Hygiene: *out}, nil)
}

// A base's duplicates, on both doors behind the read scope: the pairs of near documents as one page — identifiers
// and figures alone —, and the way the console deprecates one of a pair: the standing door of a concept, asked by the
// page itself; no write is this route's.

// duplicatesListView is GET /bundles/{slug}/hygiene/duplicates' answer: the bundle, the page's pairs — never null —,
// how many pairs stand and how many both ways, identity false where no embeddings provider is configured, and
// next_cursor where the next page starts, absent on the last. No title, no description and no line of a body is in it.
type duplicatesListView struct {
	Bundle     string           `json:"bundle"`
	Identity   bool             `json:"identity"`
	Pairs      []store.NearPair `json:"pairs"`
	Total      int64            `json:"total"`
	Mutual     int64            `json:"mutual"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

// duplicatesCursor is the route's opaque cursor: the base64url of a name of this route's own, the bundle and of the
// last row's place — its score as the server printed it and its two paths —, so one sent with another bundle, or made
// by another route, is refused rather than followed. It is not signed: the service holds the token to its bundles on
// every call.
type duplicatesCursor struct {
	Route  string `json:"r"`
	Bundle string `json:"b"`
	Score  string `json:"s"`
	A      string `json:"a"`
	B      string `json:"p"`
}

// duplicatesCursorRoute is the name a cursor of this route carries: another route's cursor of the same bundle — a
// review's, whose bundle is under the same name — carries none, and is refused whatever its fields would read as here.
const duplicatesCursorRoute = "hygiene/duplicates"

// bundleDuplicates answers one page of a base's duplicates, the heaviest pair first. The limit is 1 to a hundred —
// anything at or under zero and above a hundred answers a hundred — and a cursor of another bundle, another route's,
// or one naming no place is 400 before anything is read.
func (h *Handler) bundleDuplicates(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	after, err := duplicatesAfter(r.URL.Query().Get("cursor"), slug)
	if err != nil {
		respond(w, nil, err)
		return
	}
	ask := service.DuplicatesQuery{Limit: httpx.QueryInt(r, paramLimit, 0), After: after}
	page, err := h.svc.DuplicatesOf(r.Context(), adminToken(r), slug, &ask)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := duplicatesListView{Bundle: slug, Identity: page.Identity, Pairs: page.Pairs, Total: page.Total, Mutual: page.Mutual}
	if page.Next != nil {
		raw, _ := json.Marshal(duplicatesCursor{Route: duplicatesCursorRoute, Bundle: slug, Score: page.Next.Score, A: page.Next.A, B: page.Next.B}) //nolint:errchkjson // four texts
		view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	respond(w, view, nil)
}

// duplicatesAfter is where a page of the duplicates starts: nil without a cursor; with one, the row it names when it is
// this route's own and this base's. Another base's, another route's, or one naming no place — no score, or a path
// wanting — is refused: following it would skip rows, or ask the store for a place that is not one.
func duplicatesAfter(cursor, slug string) (*store.NearPairsCursor, error) {
	if cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c duplicatesCursor
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Route != duplicatesCursorRoute {
		return nil, fmt.Errorf("%w: the cursor is not one this route made; start again without it", service.ErrInvalidSort)
	}
	if c.Bundle != slug {
		return nil, fmt.Errorf("%w: the cursor belongs to another bundle; start again without it", service.ErrInvalidSort)
	}
	if c.Score == "" || c.A == "" || c.B == "" {
		return nil, fmt.Errorf("%w: the cursor names no place in the page; start again without it", service.ErrInvalidSort)
	}
	// The score is cast by the store to a real: one it could not take — a word, a figure beyond a real — reached its
	// statement and was a 500. A cursor this route made carries a finite one, and keeps its text as the server printed it.
	if n, err := strconv.ParseFloat(c.Score, 32); err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil, fmt.Errorf("%w: the cursor names no place in the page; start again without it", service.ErrInvalidSort)
	}
	return &store.NearPairsCursor{Score: c.Score, A: c.A, B: c.B}, nil
}
