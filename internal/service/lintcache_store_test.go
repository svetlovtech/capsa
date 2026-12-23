package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// A bundle's lint between two of its writes, over the store on the server; its last test asks the cache alone.

// countingStore is a store as the cache asks of it: the listings of a bundle's files and the readings of a
// bundle's number, each counted. Every other method is the store's own.
type countingStore struct {
	store.Store
	listings, heads int
}

func (c *countingStore) ListConceptContents(ctx context.Context, slug string) ([]store.ConceptContent, error) {
	c.listings++
	return c.Store.ListConceptContents(ctx, slug)
}

func (c *countingStore) BundleAuditHead(ctx context.Context, bundleID string) (int64, error) {
	c.heads++
	return c.Store.BundleAuditHead(ctx, bundleID)
}

// Unwrap answers the store counted: the store on PostgreSQL follows a wrapper where a statement needs its own type.
func (c *countingStore) Unwrap() store.Store { return c.Store }

// storeLintAnswers is what a reader asks of a stored bundle — the hygiene, three reviews and a lint — as the
// tools marshal it: JSON, compared as bytes.
func storeLintAnswers(t *testing.T, svc *Service, reader *store.Token, before func()) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	put := func(name string, v any) {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		out[name] = raw
	}
	before()
	h, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	put("hygiene", h)
	for _, review := range []string{ReviewAll, string(ReviewIsland), string(ReviewStale)} {
		before()
		_, rev, err := svc.ReviewHygiene(t.Context(), reader, "kb", review)
		require.NoError(t, err)
		put("review "+review, rev)
	}
	before()
	rep, err := svc.LintBundle(t.Context(), reader, "kb", okf.LintOptions{})
	require.NoError(t, err)
	put("lint", rep)
	return out
}

// What the cache answers is what the lint answers without it — byte for byte as the tools marshal it — before a
// write and after one: the new state at once. Five reads are one listing; a write of another bundle is no miss.
func TestTheCachedLintIsByteForByteTheLint(t *testing.T) {
	st := teststore.Store(t)
	seeded := New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, seeded, store.ScopeWrite)
	for _, f := range hygieneFiles {
		_, _, err := seeded.PutConcept(t.Context(), writer, "kb", f.path, f.content)
		require.NoError(t, err, f.path)
	}
	counted := &countingStore{Store: st}
	plain := &countingStore{Store: st}
	cached := New(counted, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	uncached := New(plain, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	fixed := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC) // an age is counted at the same day by both
	cached.now, uncached.now = func() time.Time { return fixed }, func() time.Time { return fixed }
	reader := token(t, cached, store.ScopeRead)
	b, err := st.GetBundle(t.Context(), "kb")
	require.NoError(t, err)

	nothing := func() {}
	everyTime := func() { uncached.lints.drop(b.ID) } // the lint without the cache: every read lints again
	was := storeLintAnswers(t, uncached, reader, everyTime)
	got := storeLintAnswers(t, cached, reader, nothing)
	assert.Equal(t, was, got, "the cached answers are the lint's, byte for byte")
	assert.Equal(t, 5, plain.listings, "without the cache every read lints")
	assert.Equal(t, 1, counted.listings, "with it five reads are one listing of the bundle")
	assert.Equal(t, 5, counted.heads, "and its number is read at every one: the number is the key")

	_, _, err = seeded.PutConcept(t.Context(), writer, "other", "notes/jotted", "---\ntype: Note\ntitle: jotted\n---\n# jotted\n")
	require.NoError(t, err)
	assert.Equal(t, storeLintAnswers(t, uncached, reader, everyTime), storeLintAnswers(t, cached, reader, nothing),
		"a write of another bundle moves nothing")
	assert.Equal(t, 1, counted.listings, "and is no miss")

	// The island is linked: the bundle's next lint says so, and the read after the write answers it at once.
	_, _, err = seeded.PutConcept(t.Context(), writer, "kb", "run/linker",
		"---\ntype: How-to\ntitle: The linker\ndescription: A way to the notes\n---\n# linker\n\nSee [notes](notes.md).\n")
	require.NoError(t, err)
	now := storeLintAnswers(t, uncached, reader, everyTime)
	assert.Equal(t, now, storeLintAnswers(t, cached, reader, nothing),
		"after a write of the bundle the answers are the new lint's, byte for byte")
	assert.NotEqual(t, was["hygiene"], now["hygiene"], "and the new lint is not the old one")
	assert.Equal(t, 2, counted.listings, "a write of the bundle is a miss: one lint more")
}

// bareFindings is how many findings of the bundle's lint stand on the bare note.
func bareFindings(t *testing.T, svc *Service, reader *store.Token) int {
	t.Helper()
	rep, err := svc.LintBundle(t.Context(), reader, "kb", okf.LintOptions{})
	require.NoError(t, err)
	n := 0
	for _, f := range rep.Findings {
		if f.Path == "notes/bare.md" {
			n++
		}
	}
	return n
}

// A fixing lint that applies drops the bundle's lint: the read after it answers the bundle as it stands now, from
// a lint made again. A dry run writes, drops nothing and lints nothing new: the read after it is answered from the
// lint that stands.
func TestAFixingLintDropsTheBundleSLint(t *testing.T) {
	counted := &countingStore{Store: teststore.Store(t)}
	svc := New(counted, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeWrite)
	for path, content := range map[string]string{
		"notes/bare":   "---\ntype: Note\n---\n# Bare fact\n\nA fact with no title.\n",
		"notes/linked": "---\ntype: Note\ntitle: Linked\n---\n# Linked\n\nSee [bare](bare.md).\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, content)
		require.NoError(t, err, path)
	}
	reader := token(t, svc, store.ScopeRead)
	_, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	require.Equal(t, 1, counted.listings)
	before := bareFindings(t, svc, reader)
	require.Greater(t, before, 1, "the premise: findings, and one the fixer takes away")

	_, fixed, err := svc.FixBundle(t.Context(), writer, "kb", false)
	require.NoError(t, err)
	assert.Len(t, fixed, 2, "a dry run: what would change, and nothing written")
	listed := counted.listings
	assert.Equal(t, before, bareFindings(t, svc, reader), "a dry run leaves the bundle as it was")

	_, fixed, err = svc.FixBundle(t.Context(), writer, "kb", true)
	require.NoError(t, err)
	assert.Len(t, fixed, 2)
	after := bareFindings(t, svc, reader)
	assert.Less(t, after, before, "the read after an apply answers the bundle as fixed")
	assert.Greater(t, counted.listings, listed+1, "an apply lints the bundle again: the lint of before is kept no more")
	listed = counted.listings
	assert.Equal(t, after, bareFindings(t, svc, reader))
	assert.Equal(t, listed, counted.listings, "and the lint made after the fix stands until the next write")
}

// With the setting on a base's number is read in the database of its own, where its rows are — never in the
// home's. A write in the home moves nothing: the base's lint stands. A write of the base is a miss.
func TestABaseSHeadIsReadInTheDatabaseOfItsBase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	var (
		mu    sync.Mutex
		bases []*countingStore // the stores of the bases' databases, as the registry opened them
	)
	open := teststore.BaseOpener(t, dsn)
	inHome := &countingStore{Store: home}
	svc := New(inHome, nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config{DatabasePerBase: true, OpenDatabase: func(ctx context.Context, database string) (store.Store, error) {
			st, err := open(ctx, database)
			if err != nil {
				return nil, err
			}
			c := &countingStore{Store: st}
			mu.Lock()
			bases = append(bases, c)
			mu.Unlock()
			return c, nil
		}})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "fresh-head", "notes/jotted", "---\ntype: Note\ntitle: jotted\n---\n# jotted\n")
	require.NoError(t, err)
	b, err := home.GetBundle(t.Context(), "fresh-head")
	require.NoError(t, err)
	name := store.DatabaseName(b.ID, "fresh-head")
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
	})
	assert.Equal(t, name, b.Database, "the base stands in a database of its own")
	mu.Lock()
	require.Len(t, bases, 1, "and its store was opened once")
	base := bases[0]
	mu.Unlock()

	reader := token(t, svc, store.ScopeRead)
	_, err = svc.Hygiene(t.Context(), reader, "fresh-head")
	require.NoError(t, err)
	assert.Equal(t, 1, base.heads, "the base's number is asked of the database of its own")
	assert.Equal(t, 1, base.listings)
	assert.Zero(t, inHome.heads, "and never of the home")

	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "beside", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, err = svc.Hygiene(t.Context(), reader, "fresh-head")
	require.NoError(t, err)
	assert.Equal(t, 2, base.heads, "the number is asked at every call")
	assert.Equal(t, 1, base.listings, "a write in the home is no miss: the base's lint stands")

	_, _, err = svc.PutConcept(t.Context(), writer, "fresh-head", "notes/second", "---\ntype: Note\ntitle: second\n---\n# second\n")
	require.NoError(t, err)
	_, err = svc.Hygiene(t.Context(), reader, "fresh-head")
	require.NoError(t, err)
	assert.Equal(t, 2, base.listings, "a write of the base is a miss: its lint is made again in its own database")
	assert.Equal(t, 3, base.heads)
	assert.Zero(t, inHome.heads)
}

// A caller that comes for a lint after the one it missed ended takes the entry that lint kept, and reads the
// bundle no second time: it asked the cache before that lint ended and found no entry, and finds no flight
// after — the entry is read again under the lock —, and its run is not called. The entry answers under its own
// number alone, and makes the bundle the latest use, as a get does. A flight that stands is waited on still: the
// answer is the wait's own, and the caller's run is not called either. No server is asked: the cache alone.
func TestALateCallerOfALintIsAnsweredFromTheEntry(t *testing.T) {
	var c lintCache
	never := func(context.Context) (*lintSnapshot, error) {
		t.Error("the lint was made again")
		return nil, errors.New("the lint was made again")
	}
	key := lintKey{bundle: "kb", head: 3}
	entry := &lintSnapshot{bundle: key.bundle, head: key.head}
	c.keep(entry)
	c.keep(&lintSnapshot{bundle: "other", head: 0})
	require.Equal(t, []string{"kb", "other"}, c.held)

	snap, err := c.lint(t.Context(), key, never)
	require.NoError(t, err)
	assert.Same(t, entry, snap, "a late caller takes the cache's answer")
	assert.Equal(t, []string{"other", "kb"}, c.held, "and the bundle is the latest use, as a get makes it")
	assert.Nil(t, c.flights[key], "no flight was made")

	// Under another number no entry stands: the lint is made.
	next := lintKey{bundle: "kb", head: 4}
	made := &lintSnapshot{bundle: "kb", head: 4}
	snap, err = c.lint(t.Context(), next, func(context.Context) (*lintSnapshot, error) { return made, nil })
	require.NoError(t, err)
	assert.Same(t, made, snap, "the entry of another number answers nothing")

	// A flight that stands is waited on: the caller answers the wait's own error, a context that ended. No entry
	// stands under this key, so the lint is a flight; it is held until the caller has answered, so it stood for
	// the whole of the wait — no timing stands for that.
	ctx := t.Context()
	inFlight := lintKey{bundle: "kb", head: 5}
	entered, release := make(chan struct{}), make(chan struct{})
	flight := make(chan error, 1)
	go func() {
		_, err := c.lint(ctx, inFlight, func(context.Context) (*lintSnapshot, error) {
			close(entered)
			<-release
			return made, nil
		})
		flight <- err
	}()
	<-entered
	late, cancel := context.WithCancel(ctx)
	cancel()
	_, err = c.lint(late, inFlight, never)
	assert.ErrorIs(t, err, context.Canceled, "a caller of a flight that stands waits on it")
	close(release)
	require.NoError(t, <-flight)
}
