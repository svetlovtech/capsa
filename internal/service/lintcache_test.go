package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A bundle's lint is made once between two of its writes. These ask no server: what is pinned is the cache, by
// what it asks of a store as a lint sees it alone.

// lintStore is a store as a lint sees it: the bundles by slug, the number of each one's audit rows, and their
// files. Every reading of the files is counted, and one is held until hold closes when it is set; held closes
// once, when the first reading has come; replace, when set, runs inside a reading — after the bundle's number
// was read, before its files are answered. Every other method is nobody's here.
type lintStore struct {
	store.Store
	bundles    map[string]*store.Bundle // by slug
	heads      map[string]int64         // by the bundle's id
	files      map[string][]store.ConceptContent
	listings   atomic.Int64
	numbers    atomic.Int64
	hold, held chan struct{}
	heldOnce   sync.Once
	refused    bool
	replace    func()
}

func newLintStore(slugs ...string) *lintStore {
	st := &lintStore{bundles: map[string]*store.Bundle{}, heads: map[string]int64{}, files: map[string][]store.ConceptContent{}}
	for _, slug := range slugs {
		b := store.DraftBundle(slug, slug, "", "0.3", nil)
		st.bundles[slug] = b
		st.heads[b.ID] = 0
		st.files[slug] = []store.ConceptContent{{Path: "notes/alone", Version: 1, UpdatedAt: time.Unix(0, 0).UTC(),
			Content: "---\ntype: Note\ntitle: Alone\n---\n# alone\n"}}
	}
	return st
}

func (s *lintStore) GetBundle(_ context.Context, slug string) (*store.Bundle, error) {
	b, ok := s.bundles[slug]
	if !ok {
		return nil, store.ErrNotFound
	}
	return b, nil
}

func (s *lintStore) BundleAuditHead(_ context.Context, bundleID string) (int64, error) {
	s.numbers.Add(1)
	return s.heads[bundleID], nil
}

func (s *lintStore) ListConceptContents(_ context.Context, slug string) ([]store.ConceptContent, error) {
	s.listings.Add(1)
	if s.held != nil {
		s.heldOnce.Do(func() { close(s.held) })
	}
	if s.hold != nil {
		<-s.hold
	}
	if s.replace != nil {
		s.replace()
	}
	if s.refused {
		return nil, errors.New("the listing is refused")
	}
	return s.files[slug], nil
}

// write is a write of the bundle: its row takes the next number, and the bundle's head moves.
func (s *lintStore) write(slug string) {
	s.heads[s.bundles[slug].ID]++
}

func lintService(st store.Store) *Service {
	return New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
}

// Between two of a bundle's writes its lint is answered from the cache: the hygiene, the review and a lint read
// the bundle once, and the number of its rows at every call. A write of another bundle is no miss; a write of the
// bundle is. What a caller gets is its own: a report cut by one leaves the entry whole.
func TestALintIsAnsweredOnceBetweenTwoWritesOfItsBundle(t *testing.T) {
	st := newLintStore("kb", "other")
	svc := lintService(st)
	reader := &store.Token{Name: "reader"}

	first, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	second, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Equal(t, first.HygieneSummary, second.HygieneSummary)
	assert.Equal(t, int64(1), st.listings.Load(), "a hit reads the bundle no more")
	assert.Equal(t, int64(2), st.numbers.Load(), "and asks its number at every call: the number is the key")

	st.write("other")
	_, _, err = svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	cut, err := svc.LintBundle(t.Context(), reader, "kb", okf.LintOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, cut.Findings)
	cut.Findings = nil // a caller's cut: the tool keeps one concept's findings
	whole, err := svc.LintBundle(t.Context(), reader, "kb", okf.LintOptions{})
	require.NoError(t, err)
	assert.NotEmpty(t, whole.Findings, "the entry is whole after a caller's cut")
	assert.Equal(t, int64(1), st.listings.Load(), "the hygiene, the review and a lint answer one lint; a write of another bundle is no miss")

	st.write("kb")
	_, rev, err := svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	require.Len(t, rev.Candidates, 1)
	assert.Equal(t, 1, rev.Candidates[0].Version, "a candidate's version is the listing's")
	assert.Equal(t, int64(2), st.listings.Load(), "a write of the bundle is a miss: the lint is made again")
	_, err = svc.Hygiene(t.Context(), reader, "missing")
	assert.ErrorIs(t, err, ErrNoBundle)
	assert.Equal(t, int64(2), st.listings.Load(), "an unknown bundle is refused before its files")
}

// N callers of one lint wait on it: the bundle is read once. The first reading is held by a channel until the
// callers have come — no sleep stands for the proof — and the readings are counted. The release is no proof by
// itself: a caller may come to the cache after the first lint ended, its reading of the entry made before — and
// the fake closes held at the first reading alone, so it says nothing of a second. The count is what is asked:
// such a caller takes the entry the first lint kept, because lintCache.lint reads it again under its lock.
func TestConcurrentCallsWaitOnOneLint(t *testing.T) {
	st := newLintStore("kb")
	st.hold, st.held = make(chan struct{}), make(chan struct{})
	svc := lintService(st)
	reader := &store.Token{Name: "reader"}
	const callers = 8
	var (
		started = make(chan struct{})
		wg      sync.WaitGroup
		errs    = make(chan error, callers)
	)
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			<-started
			if _, err := svc.Hygiene(t.Context(), reader, "kb"); err != nil {
				errs <- err
			}
		}()
	}
	close(started)
	<-st.held // the first reading is in, and held
	close(st.hold)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, int64(1), st.listings.Load(), "N callers, one reading of the bundle")
}

// A bundle deleted after a read resolved it, and its slug taken by another before its files were listed, is
// linted by nobody: the listing answers the other's files, and the read is made again under the bundle that
// stands — its candidates alone, never the other's files under the first's number. The bundle that took the
// slug is admitted again: a token that may not read it has an unknown bundle. A bundle deleted with its slug
// left to nobody is unknown too.
func TestABundleThatLeftItsSlugIsLintedByNobody(t *testing.T) {
	st := newLintStore("kb")
	aNote := func(at, title string) []store.ConceptContent {
		return []store.ConceptContent{{Path: at, Version: 1, UpdatedAt: time.Unix(0, 0).UTC(),
			Content: "---\ntype: Note\ntitle: " + title + "\n---\n# " + title + "\n"}}
	}
	// take is what happens between the reading of a bundle's number and the answer of its listing: the bundle
	// under the slug is deleted, and another is made there.
	take := func(files ...store.ConceptContent) *store.Bundle {
		next := store.DraftBundle("kb", "kb", "", "0.3", nil)
		st.heads[next.ID] = 0
		st.files["kb"] = files
		st.replace = func() {
			st.replace = nil
			st.bundles["kb"] = next
		}
		return next
	}
	reader := &store.Token{Name: "reader"}

	second := take(aNote("notes/second", "Second")...)
	svc := lintService(st)
	_, rev, err := svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	require.Len(t, rev.Candidates, 1)
	assert.Equal(t, "notes/second", rev.Candidates[0].Path, "the candidates are the bundle's that stands under the slug")
	assert.Equal(t, int64(2), st.listings.Load(), "the listing that answered another's files is no lint: the bundle is listed again")
	_, err = svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Equal(t, int64(2), st.listings.Load(), "and the lint that stands is kept: a hit reads no more")

	take(aNote("notes/third", "Third")...)
	st.write("kb") // a write of the second: its lint is a miss, and the listing of the new one answers the third's
	ofSecond := &store.Token{Name: "second-only", BundleIDs: []string{second.ID}}
	_, _, err = svc.ReviewHygiene(t.Context(), ofSecond, "kb", ReviewAll)
	require.ErrorIs(t, err, ErrNoBundle, "the bundle that took the slug is admitted again, and is not this token's")
	assert.Equal(t, int64(3), st.listings.Load(), "one listing answered the third's files; the second read refused before any")

	st.replace = func() {
		st.replace = nil
		delete(st.bundles, "kb")
		st.files["kb"] = nil
	}
	_, _, err = svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.ErrorIs(t, err, ErrNoBundle, "a bundle deleted, its slug left to nobody, is unknown")
}

// A lint that failed is kept by nobody: the next caller makes its own.
func TestAFailedLintIsKeptByNobody(t *testing.T) {
	st := newLintStore("kb")
	st.refused = true
	svc := lintService(st)
	reader := &store.Token{Name: "reader"}
	_, err := svc.Hygiene(t.Context(), reader, "kb")
	require.Error(t, err)
	st.refused = false
	_, err = svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Equal(t, int64(2), st.listings.Load())
}

// The cache keeps at most lintCacheBound bundles, the least recently used the first to leave; an entry is
// answered under its own number alone, and a drop takes it away.
func TestTheLintCacheKeepsItsBound(t *testing.T) {
	var c lintCache
	kept := func(i int) *lintSnapshot {
		return &lintSnapshot{bundle: fmt.Sprintf("b%d", i), head: int64(i)}
	}
	for i := range lintCacheBound {
		c.keep(kept(i))
	}
	require.NotNil(t, c.get("b0", 0), "the first of the bound still stands")
	assert.Nil(t, c.get("b0", 1), "and under another number nothing stands")
	c.keep(kept(lintCacheBound))
	assert.Len(t, c.held, lintCacheBound)
	assert.Nil(t, c.get("b1", 1), "the least recently used left: b0 was asked for, b1 was not")
	assert.NotNil(t, c.get("b0", 0))
	assert.NotNil(t, c.get(fmt.Sprintf("b%d", lintCacheBound), int64(lintCacheBound)))

	c.keep(&lintSnapshot{bundle: "b0", head: 7})
	assert.Nil(t, c.get("b0", 0), "a bundle has one entry: the new one stands for the old")
	assert.NotNil(t, c.get("b0", 7))
	assert.Len(t, c.held, lintCacheBound)
	c.drop("b0")
	assert.Nil(t, c.get("b0", 7), "a drop takes the entry away: the next read lints again")
	assert.Len(t, c.held, lintCacheBound-1)
}
