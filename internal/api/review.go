package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The review of a stored bundle: a page of the concepts to look at first, the candidates of six reasons
// ranked the rare and the grave first — as memory_health answers them with review. Identifiers and figures
// alone: no title, no description and no line of a body is in an answer, and age_days is a figure.

// A page of a review: absent is 50 candidates, and never more than 100.
const (
	reviewPageSize = 50
	reviewPageMax  = 100
)

// reviewView is one page of a bundle's review, with the cursor behind its last candidate when more follow.
type reviewView struct {
	service.Review
	NextCursor string `json:"next_cursor,omitempty"`
}

// A review's cursor is opaque: the base64url of the candidate a page stopped behind — at the place of
// its first reason, for a ranked list is not ordered by the path alone — and of the bundle and the
// reason the page was answered for, so one sent with another is refused rather than followed. It is not
// signed: the service holds the token to its bundles on every call.
type reviewCursor struct {
	Bundle string `json:"b"`
	Reason string `json:"r"`
	After  string `json:"after"`
	Place  int    `json:"pl"`
}

// bundleReview answers one page of a stored bundle's review: reason names one of the review's reasons,
// or all — the default —; the candidates are then those that carry it, in the order of all. One lint and
// one read of each candidate, through the service, so a bundle the token may not read is not found.
func (h *Handler) bundleReview(w http.ResponseWriter, r *http.Request) {
	slug, reason := r.PathValue("slug"), r.URL.Query().Get("reason")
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
	_, rev, err := h.svc.ReviewHygiene(r.Context(), adminToken(r), slug, reason)
	if err != nil {
		respond(w, nil, err)
		return
	}
	at, err := reviewAfter(r.URL.Query().Get("cursor"), slug, reason)
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, reviewPage(rev, at, limit, slug, reason), nil)
}

// reviewAfter is where a page of a review starts: nil without a cursor; with one, the candidate it
// names when it is this review's own. Another's is refused: following it would skip or repeat candidates.
func reviewAfter(cursor, slug, reason string) (*reviewCursor, error) {
	if cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c reviewCursor
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return nil, fmt.Errorf("%w: the cursor is not one this route made; start again without it", service.ErrInvalidSort)
	}
	if c.Bundle != slug || c.Reason != reason {
		return nil, fmt.Errorf("%w: the cursor belongs to another review (another bundle or reason); start again without it", service.ErrInvalidSort)
	}
	return &c, nil
}

// reviewPage is the page the limit makes of a review behind the place a cursor names. A candidate stands
// at the place of its first reason in the order of the reasons and by its path: the page opens behind
// that place, and next_cursor names its last candidate when more follow. Total and by_reason are the
// bundle's, whatever the page holds.
func reviewPage(rev *service.Review, at *reviewCursor, limit int, slug, reason string) reviewView {
	view := reviewView{Total: rev.Total, ByReason: rev.ByReason, Candidates: []service.ReviewCandidate{}}
	for i := range rev.Candidates {
		c := &rev.Candidates[i]
		place := service.ReviewPlace(c.Reasons[0].Rule)
		if at != nil && (place < at.Place || (place == at.Place && c.Path <= at.After)) {
			continue
		}
		if len(view.Candidates) == limit {
			last := view.Candidates[len(view.Candidates)-1]
			raw, _ := json.Marshal(reviewCursor{Bundle: slug, Reason: reason, After: last.Path, Place: service.ReviewPlace(last.Reasons[0].Rule)})
			view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
			break
		}
		view.Candidates = append(view.Candidates, *c)
	}
	return view
}
