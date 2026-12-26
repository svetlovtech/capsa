package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The review of a stored bundle comes from the lint the hygiene makes and from memory_list's listing: the
// hygiene's own counts beside it, a version and an age a candidate, and a foreign bundle as an unknown one.
func TestReviewHygieneOfAStoredBundle(t *testing.T) {
	var logs bytes.Buffer
	svc := New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeWrite)
	for _, f := range hygieneFiles {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", f.path, f.content)
		require.NoError(t, err, f.path)
	}
	reader := token(t, svc, store.ScopeRead)
	h, rev, err := svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	hygiene, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Equal(t, hygiene.HygieneSummary, h.HygieneSummary, "the hygiene beside the review is Hygiene's own")

	paths := make([]string, len(rev.Candidates))
	for i, c := range rev.Candidates {
		paths[i] = c.Path
		assert.Positive(t, c.Version, c.Path)
		assert.GreaterOrEqual(t, c.Reasons[0].Figures.AgeDays, 0, c.Path)
	}
	assert.Equal(t, []string{"services/joy", "run/notes", "services/alone", "run/deploy"}, paths)
	assert.Equal(t, map[ReviewReason]int{"stale": 1, "shared_title": 0, "superseded_loop": 0, "links_to_deprecated": 0, "island": 2, "dangling_link": 1}, rev.ByReason)
	assert.Equal(t, 4, rev.Total)

	_, one, err := svc.ReviewHygiene(t.Context(), reader, "kb", "island")
	require.NoError(t, err)
	require.Len(t, one.Candidates, 2)
	assert.Equal(t, "run/notes", one.Candidates[0].Path)
	assert.Equal(t, "services/alone", one.Candidates[1].Path)
	assert.Equal(t, rev.ByReason, one.ByReason, "the figures are the bundle's")

	// The token's restriction: a foreign bundle is not found, and an unknown review is refused.
	_, _, err = svc.PutConcept(t.Context(), writer, "other", "notes/jotted", "---\ntype: Note\ntitle: jotted\n---\n# jotted\n")
	require.NoError(t, err)
	_, restricted, err := svc.tokens.CreateToken(t.Context(), "admin", "other-only", []string{store.ScopeRead}, []string{"other"})
	require.NoError(t, err)
	_, _, err = svc.ReviewHygiene(t.Context(), restricted, "kb", ReviewAll)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers like an unknown one")
	_, _, err = svc.ReviewHygiene(t.Context(), reader, "kb", "near")
	require.ErrorIs(t, err, ErrUnknownReview)

	// Identifiers and figures alone leave the service, and no log line carries more.
	raw, err := json.Marshal(rev)
	require.NoError(t, err)
	for _, secret := range hygieneSecrets {
		assert.NotContains(t, string(raw), secret)
		assert.NotContains(t, logs.String(), secret)
	}
}

// movingStore is the store of a review a writer is at work on: once the lint has read the bundle's files, it
// writes — once. It counts what a review asks of the store: the listings, and a read by candidate.
type movingStore struct {
	store.Store
	after      func()
	listings   int
	candidates int
}

func (m *movingStore) ListConceptContents(ctx context.Context, slug string) ([]store.ConceptContent, error) {
	m.listings++
	rows, err := m.Store.ListConceptContents(ctx, slug)
	if m.after != nil {
		m.after()
	}
	return rows, err
}

func (m *movingStore) GetConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	m.candidates++
	return m.Store.GetConceptOf(ctx, b, path)
}

// A page of a review is answered with one listing and no read by candidate: a candidate's version is the version
// that was linted, from the listing the lint read. A write between that listing and the answer moves the bundle's
// number, and the review under it lints again: the finding is then the new version's. A finding of the version
// before is never labelled with the version after.
func TestReviewLabelsAFindingWithTheVersionThatWasLinted(t *testing.T) {
	st := teststore.Store(t)
	moved := &movingStore{Store: st}
	plain := New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, plain, store.ScopeWrite)
	for _, f := range hygieneFiles {
		_, _, err := plain.PutConcept(t.Context(), writer, "kb", f.path, f.content)
		require.NoError(t, err, f.path)
	}
	svc := New(moved, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	reader := token(t, svc, store.ScopeRead)
	_, fresh, err := svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	require.Len(t, fresh.Candidates, 4)
	deployed := ReviewCandidate{Path: "run/deploy", Type: "How-to", Status: "stable", Version: 1,
		Reasons: []ReviewFinding{{Rule: "OKF-I007", Name: "broken-link"}}}
	assert.Equal(t, deployed, fresh.Candidates[3], "the premise: one dangling link at version 1, and no count under two findings")
	assert.Equal(t, 1, moved.listings, "one listing")
	assert.Zero(t, moved.candidates, "and no read by candidate: the versions are the listing's")

	// The lint read one dangling link; after that listing the concept is written again with three.
	moved.after = func() {
		moved.after = nil
		reads := moved.candidates // the write reads the concept itself: none of a review's
		view, _, err := svc.PutConcept(t.Context(), writer, "kb", "run/deploy.md",
			"---\ntype: How-to\ntitle: Deploy\npriority: high\n---\n# deploy\n\nSee [gone](gone.md), [vanished](vanished.md) and [lost](lost.md).\n")
		require.NoError(t, err)
		require.Equal(t, 2, view.Version)
		moved.candidates = reads
	}
	again := New(moved, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	_, rev, err := again.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	require.Len(t, rev.Candidates, 4)
	assert.Equal(t, deployed, rev.Candidates[3], "the page answers what it linted: a write after the listing is the next review's")
	assert.Equal(t, 2, moved.listings)
	assert.Zero(t, moved.candidates)

	// The next review, after the write: under the bundle's new number, the finding is the new version's.
	_, after, err := again.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	require.Len(t, after.Candidates, 4)
	assert.Equal(t, ReviewCandidate{Path: "run/deploy", Type: "How-to", Status: "stable", Version: 2,
		Reasons: []ReviewFinding{{Rule: "OKF-I007", Name: "broken-link", Figures: ReviewFigure{Findings: 3}}}}, after.Candidates[3],
		"three dangling links at version 2: a finding of version 1 is never labelled 2")
	assert.Equal(t, 3, moved.listings, "a lint under the new number")
	_, once, err := again.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	assert.Equal(t, after, once)
	assert.Equal(t, 3, moved.listings, "and the next page answers it: the lint stands between two writes")
}

// With the setting on a review is read in the database of its base, as every read of a base is: its
// candidates are those that stand there, and what stands in another base's database is none of them.
func TestAReviewIsReadInTheDatabaseOfItsBase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for slug, files := range map[string][][2]string{
		"fresh-review": {
			{"services/joy", "---\ntype: Service\ntitle: The joy of the service\ndescription: What it feels like\nstale_after: 2020-01-01\n---\n# joy\n\nSee [bridge](chat.md).\n"},
			{"services/chat", "---\ntype: Service\ntitle: The bridge\ndescription: How they talk\n---\n# chat\n\nSee [joy](joy.md).\n"},
		},
		"other-review": {{"notes/jotted", "---\ntype: Note\ntitle: jotted\n---\n# jotted\n"}},
	} {
		for _, f := range files {
			_, _, err := svc.PutConcept(t.Context(), writer, slug, f[0], f[1])
			require.NoError(t, err, f[0])
		}
		b, err := home.GetBundle(t.Context(), slug)
		require.NoError(t, err, "the base stands in the registry of the home")
		name := store.DatabaseName(b.ID, slug)
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		})
		assert.Equal(t, name, b.Database, "the registry's row names the database")
	}
	reader := token(t, svc, store.ScopeRead)
	_, rev, err := svc.ReviewHygiene(t.Context(), reader, "fresh-review", ReviewAll)
	require.NoError(t, err)
	assert.Equal(t, []ReviewCandidate{{Path: "services/joy", Type: "Service", Status: "stable", Version: 1,
		Reasons: []ReviewFinding{{Rule: "OKF-I005", Name: "stale", Figures: ReviewFigure{AgeDays: rev.Candidates[0].Reasons[0].Figures.AgeDays}}}}},
		rev.Candidates, "the base's stale concept alone: the other base's island stands in another database")
	assert.Equal(t, map[ReviewReason]int{"stale": 1, "shared_title": 0, "superseded_loop": 0, "links_to_deprecated": 0, "island": 0, "dangling_link": 0}, rev.ByReason)
	_, other, err := svc.ReviewHygiene(t.Context(), reader, "other-review", ReviewAll)
	require.NoError(t, err)
	require.Len(t, other.Candidates, 1)
	assert.Equal(t, "notes/jotted", other.Candidates[0].Path, "each base is reviewed in its own database")
	assert.Equal(t, "CAPSA-I015", other.Candidates[0].Reasons[0].Rule)
}

// replacingStore is the store of a page read while its bundle is replaced: once the lint has read the bundle's
// number, and before it lists the files, replace runs — once — and the read goes on.
type replacingStore struct {
	store.Store
	replace func()
}

func (r *replacingStore) BundleAuditHead(ctx context.Context, bundleID string) (int64, error) {
	head, err := r.Store.BundleAuditHead(ctx, bundleID)
	if f := r.replace; f != nil {
		r.replace = nil
		f()
	}
	return head, err
}

// Unwrap answers the store wrapped: the store on PostgreSQL follows a wrapper where a statement needs its own type.
func (r *replacingStore) Unwrap() store.Store { return r.Store }

// A bundle deleted after a page resolved it — its slug taken by another before the lint listed its files — is
// never answered as a mix, the other's lint beside the first's counts. That lint is nobody's: the page is read
// again under the bundle that stands, with its candidates and its counts alone.
func TestReviewPageIsReadAgainWhenTheSlugIsTaken(t *testing.T) {
	plain, admin, reader := aReviewBase(t)
	replaced := &replacingStore{Store: plain.repo}
	paged := New(replaced, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	paged.now = plain.now
	// Between the reading of the first's number and the listing: the bundle is deleted, and another is made
	// under its slug — a rule, a note that links to it, and the rule written again after the note.
	replaced.replace = func() {
		require.NoError(t, plain.DeleteBundle(t.Context(), "admin", "kb"))
		for _, f := range [][2]string{{"policy/rule", reviewPolicy}, {"notes/after", reviewNote("../policy/rule.md")}} {
			_, _, err := plain.PutConcept(t.Context(), admin, "kb", f[0], f[1])
			require.NoError(t, err, f[0])
		}
		time.Sleep(2 * time.Millisecond)
		_, _, err := plain.PutConcept(t.Context(), admin, "kb", "policy/rule", reviewPolicy+"Changed after the note.\n")
		require.NoError(t, err)
	}
	rev, _, err := paged.ReviewPage(t.Context(), reader, "kb", string(ReviewSourceChanged), ReviewOpen, nil, 50)
	require.NoError(t, err)
	require.Len(t, rev.Candidates, 1, "the seventh's count is the bundle's that stands under the slug")
	c := rev.Candidates[0]
	assert.Equal(t, "notes/after", c.Path)
	require.Len(t, c.Reasons, 1)
	assert.Equal(t, []store.ReviewSource{{Path: "policy/rule", Version: 2}}, c.Reasons[0].Figures.Sources)
	assert.Equal(t, 1, rev.ByReason[ReviewSourceChanged])

	all, _, err := paged.ReviewPage(t.Context(), reader, "kb", ReviewAll, ReviewOpen, nil, 50)
	require.NoError(t, err)
	for _, c := range all.Candidates {
		assert.Equal(t, "notes/after", c.Path, "no candidate of the deleted bundle stands in the page of the one under its slug")
	}
	assert.Equal(t, 1, all.ByReason[ReviewSourceChanged])
}
