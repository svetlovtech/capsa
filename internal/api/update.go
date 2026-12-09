package api

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/updatecheck"
)

// The release check's two routes: what the last check read of GitHub's latest
// release, and a check asked now. Whole-installation data, refused to a
// bundle-restricted token like /status.

// updateView is what both routes answer: the running version, what the last
// check read, and whether that release is newer.
type updateView struct {
	// Current is the version this binary says it is.
	Current string `json:"current"`
	// State is off, unchecked, ok or failed.
	State string `json:"state"`
	// Latest is the tag of the last release a check read.
	Latest string `json:"latest,omitempty"`
	// URL is the release's page.
	URL string `json:"url,omitempty"`
	// PublishedAt is when the release was published: absent when GitHub named no time.
	PublishedAt *time.Time `json:"published_at,omitempty"`
	// CheckedAt is when the last check ended, answered or failed.
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	// Newer is true when the release read is a greater version than the running
	// one: false until one was read, and for a build that says `dev`.
	Newer bool `json:"newer"`
	// Failure is the class of the last check's failure: timeout, unreachable, status or shape.
	Failure updatecheck.Failure `json:"failure,omitempty"`
}

// updateViewOf is the state as the routes answer it: `current`, `state` and
// `newer` are always said; the rest only when a check read a release, ended
// or failed.
func updateViewOf(s updatecheck.State) updateView {
	v := updateView{Current: s.Current, State: s.Name(), Newer: s.Newer(), Failure: s.Failure}
	if s.Latest != nil {
		v.Latest, v.URL = s.Latest.Tag, s.Latest.URL
		if !s.Latest.PublishedAt.IsZero() {
			published := s.Latest.PublishedAt
			v.PublishedAt = &published
		}
	}
	if !s.CheckedAt.IsZero() {
		v.CheckedAt = &s.CheckedAt
	}
	return v
}

// update answers what the server knows of the latest release: the last
// check's answer — the schedule's or one asked on demand — or none yet. It
// asks nothing.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	respond(w, updateViewOf(h.checker.State()), nil)
}

// checkUpdate asks GitHub now and answers the same. Asked again inside a
// minute of the last check, whatever asked, it is 429 with Retry-After and
// asks nothing. With the check off it answers `off`.
func (h *Handler) checkUpdate(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	err := h.checker.Check(r.Context())
	if wait := updatecheck.RetryAfter(err); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	}
	respond(w, updateViewOf(h.checker.State()), err)
}
