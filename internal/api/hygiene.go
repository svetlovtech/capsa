package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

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

// duplicatesCursor is the route's opaque cursor: the base64url of the bundle and of the last row's place — its score as
// the server printed it and its two paths —, so one sent with another bundle is refused rather than followed. It is
// not signed: the service holds the token to its bundles on every call.
type duplicatesCursor struct {
	Bundle string `json:"b"`
	Score  string `json:"s"`
	A      string `json:"a"`
	B      string `json:"p"`
}

// bundleDuplicates answers one page of a base's duplicates, the heaviest pair first. The limit is 0 to a hundred — 0 and
// anything above a hundred answer a hundred — and a cursor of another bundle is 400 before anything is read.
func (h *Handler) bundleDuplicates(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	ask := service.DuplicatesQuery{Limit: httpx.QueryInt(r, paramLimit, 0)}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		var c duplicatesCursor
		if err != nil || json.Unmarshal(b, &c) != nil || c.Bundle != slug {
			respond(w, nil, fmt.Errorf("%w: the cursor is not one this route made, or belongs to another bundle; start again without it", service.ErrInvalidSort))
			return
		}
		ask.After = &store.NearPairsCursor{Score: c.Score, A: c.A, B: c.B}
	}
	page, err := h.svc.DuplicatesOf(r.Context(), adminToken(r), slug, &ask)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := duplicatesListView{Bundle: slug, Identity: page.Identity, Pairs: page.Pairs, Total: page.Total, Mutual: page.Mutual}
	if page.Next != nil {
		raw, _ := json.Marshal(duplicatesCursor{Bundle: slug, Score: page.Next.Score, A: page.Next.A, B: page.Next.B})
		view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	respond(w, view, nil)
}
