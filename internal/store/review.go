package store

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"time"
)

// The marks of a review: a candidate seen for the revisions it was reviewed against, and the mark taken off.
// A mark changes no knowledge, so neither is in the change feed.
const (
	ActionReviewSeen   = "review.seen"
	ActionReviewUnseen = "review.unseen"
)

// What a reviewer makes of a candidate: confirmed — the note is as its sources stand — or dismissed.
const (
	ReviewMarkConfirmed = "confirmed"
	ReviewMarkDismissed = "dismissed"
)

// ReviewCounts are the counts of the reason source_changed of a base, read with a page of either of its lists:
// Open is how many candidates the base still asks about, Standing how many marks still stand for the revisions
// their notes are in — the reviewed.
type ReviewCounts struct {
	Open     int
	Standing int
}

// ReviewSource is a source of a note as the review names it: the path and the version.
type ReviewSource struct {
	Path    string `json:"path"`
	Version int    `json:"version"`
}

// ReviewMark is a reviewer's mark on one candidate of a review: the note's path and the version reviewed, and
// Digest — ReviewDigest of the sources the note was reviewed with, as the candidate's answer carried it. It
// stands for these revisions alone: a source written after the note stands the candidate again, and the note
// written takes it out of the review. The store
// reads the note's changed sources again at the write and keeps them with the row, by path.
type ReviewMark struct {
	BundleID string    `json:"-"`
	Path     string    `json:"path"`
	Version  int       `json:"version"`
	Mark     string    `json:"mark"`
	Digest   string    `json:"digest"`
	MarkedBy string    `json:"marked_by"`
	MarkedAt time.Time `json:"marked_at"`
}

// ReviewDigest is what a candidate is marked against beside the note's version: SHA-256 over the sources by
// path, read as 64 hexadecimal characters in lower case — each source the length of its path in decimal, a
// newline, the path, a newline, its version in decimal, a newline. The length goes first: a path may hold a
// newline — ValidatePath refuses none — and without it two sources and one whose path is the two joined by a
// version would read alike. One set digests alike whatever order it is read in; another version, a source
// gone or a source another digests differently. The candidate's answer carries it as Digest, and the mark's
// request carries it back: the store digests what stands at the write and compares, so a candidate is marked
// whole or refused. A hash's Write never fails.
func ReviewDigest(s []ReviewSource) string {
	ordered := slices.Clone(s)
	SortReviewSources(ordered)
	h := sha256.New()
	for _, src := range ordered {
		_, _ = h.Write([]byte(strconv.Itoa(len(src.Path))))
		_, _ = h.Write([]byte{'\n'})
		_, _ = h.Write([]byte(src.Path))
		_, _ = h.Write([]byte{'\n'})
		_, _ = h.Write([]byte(strconv.Itoa(src.Version)))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ReviewSourceChange is one candidate of the reason source_changed of a base: a current note whose source of
// the same base — a link, a source or a resource — was written after the note's last write. Sources are the
// ones that changed, by path, each as it stands; OldestChange is the earliest of their last writes. PriorVersion
// is the newest version of the note the log holds below the one that stands, an import's left out — the version
// that stood before the change — and PriorContent its content as stored; both are zero values when the log
// reaches no such version. Identifiers, versions and figures alone: no title and no line of a body.
type ReviewSourceChange struct {
	Path           string
	Type           string
	Status         string
	Version        int
	UpdatedAt      time.Time
	Sources        []ReviewSource
	OldestChangeAt time.Time
	PriorVersion   int
	PriorContent   string
	// Mark, MarkedBy and MarkedAt are the reviewer's mark where the row is of the marks that still stand for
	// the revisions the note is in — the read ReviewMarkedStanding answers — and the zero values on a candidate
	// the base still asks about.
	Mark     string
	MarkedBy string
	MarkedAt time.Time
	// Digest is ReviewDigest of Sources: what a mark of this candidate carries back.
	Digest string
}

// SortReviewSources orders sources by path, as a mark keeps them and the read compares them.
func SortReviewSources(s []ReviewSource) {
	slices.SortFunc(s, func(a, b ReviewSource) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		}
		return a.Version - b.Version
	})
}

// The review's reason source_changed and its marks are methods of Store: ReviewSourceChanged answers the
// candidates of the reason of one base by path behind after ("" from the first), at most limit, and both counts of the base — a candidate marked for the revisions it stands in, the mark's note version and sources
// being the candidate's, is none of them; the page is limit rows and the count an aggregate, over the base's
// links by their indexes, and both counts of the base. ReviewMarkedStanding answers the other list of the reason by
// path behind after, at most limit: the marks that still stand for the revisions their notes are in — the
// candidates the open read leaves out — each with its mark, and the same counts. SetReviewMark writes a mark of one candidate and its audit row in one transaction:
// the row first, the audit row last; a row that stands is written over, and the note's path must be the
// base's (ErrNotFound for another). The note's changed sources are read again in the transaction and digested
// (ReviewDigest); a digest other than the mark's is ErrVersionConflict and writes nothing. ClearReviewMark deletes the mark of the note's path in the base and
// writes its audit row in the same transaction; a mark that stands in no row is ErrNotFound and writes no
// row.

var (
	_ = Store.ReviewSourceChanged
	_ = Store.ReviewMarkedStanding
	_ = Store.SetReviewMark
	_ = Store.ClearReviewMark
)
