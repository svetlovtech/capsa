package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// freshCountingStore is the home's store as the freshness's tests read it: it counts the statements the service asks
// of it — the count and the registry.
type freshCountingStore struct {
	store.Store
	freshness, registry int
}

func (c *freshCountingStore) Freshness(ctx context.Context, now time.Time, bundleIDs []string) ([]store.FreshnessCounts, error) {
	c.freshness++
	return c.Store.Freshness(ctx, now, bundleIDs)
}

func (c *freshCountingStore) BundlesAfter(ctx context.Context, after string, limit int) ([]store.Bundle, string, error) {
	c.registry++
	return c.Store.BundlesAfter(ctx, after, limit)
}

// docWith is a note whose frontmatter names a stale_after.
func docWith(slug, path, staleAfter string) string {
	return "---\ntype: Note\nstale_after: " + staleAfter + "\n---\n# " + slug + " " + path + "\n\nA note of the base.\n"
}

// The freshness over every base's database: with the setting on, a base in a database of its own and a base in the
// home are each counted where it lives, and the counts sum. The home's store is asked once for the count; the
// bases' databases are asked in turn. The share is the stale's over the documents, four decimals at the most, and
// null when there is no document. The token's restriction is each statement's filter: a token given one base is
// answered that base's alone.
func TestFreshnessCountsEachBaseOnce(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	ctx := t.Context()
	counting := &freshCountingStore{Store: home}
	svc := New(counting, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for slug, docs := range map[string][]string{
		"ops":  {docWith("ops", "notes/fresh", "2100-01-01"), docWith("ops", "notes/old", "2020-01-01")},
		"beta": {docWith("beta", "notes/odd", "never")},
	} {
		_, err := svc.CreateBundle(ctx, "agent", slug, "", "")
		require.NoError(t, err, slug)
		for _, doc := range docs {
			_, _, err := svc.PutConcept(ctx, writer, slug, pathOf(doc), doc)
			require.NoError(t, err, slug)
		}
	}
	// A base made with the setting off lives in the home; the service with it on counts it there.
	flat := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	inHome, err := flat.CreateBundle(ctx, "agent", "athome", "", "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "athome", "notes/gone", docWith("athome", "notes/gone", "2020-01-01"))
	require.NoError(t, err)

	now := time.Now()
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := svc.Freshness(ctx, admin, now)
	require.NoError(t, err)
	assert.Equal(t, 4, got.Documents, "the home's and the two databases' counts sum")
	assert.Equal(t, 2, got.Stale)
	assert.Equal(t, 1, got.Malformed, "a malformed stale_after is counted apart")
	require.NotNil(t, got.Share)
	assert.Equal(t, 0.5, *got.Share)
	assert.Equal(t, 3, got.BasesTotal)
	require.Len(t, got.Bases, 3)
	assert.Equal(t, []string{"athome", "ops", "beta"}, []string{got.Bases[0].Slug, got.Bases[1].Slug, got.Bases[2].Slug}, "the greatest share first")
	assert.Equal(t, BaseFreshness{Slug: "ops", Title: "ops", Documents: 2, Stale: 1}, BaseFreshness{Slug: got.Bases[1].Slug, Title: got.Bases[1].Title,
		Documents: got.Bases[1].Documents, Stale: got.Bases[1].Stale}, "a malformed one is counted apart, never among the stale")
	require.NotNil(t, got.Bases[1].Share)
	assert.Equal(t, 0.5, *got.Bases[1].Share)
	assert.Equal(t, 1, counting.freshness, "the home's store is asked once")

	restricted := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}, BundleIDs: []string{inHome.ID}}
	got, err = svc.Freshness(ctx, restricted, now)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Documents, "the base of the home alone")
	assert.Equal(t, 1, got.Stale)
	assert.Equal(t, 2, counting.freshness, "a read asks the home's store once: a base in the home asks no database of its own")
}

// pathOf is the path a note's heading names.
func pathOf(doc string) string {
	var line string
	for _, l := range splitLines(doc) {
		if len(l) > 2 && l[:2] == "# " {
			line = l[2:]
		}
	}
	parts := splitWords(line)
	return parts[len(parts)-1]
}

func splitLines(s string) []string { return strings.Split(s, "\n") }
func splitWords(s string) []string { return strings.Fields(s) }

// A base whose database cannot be opened ends the freshness with ErrBaseDatabase naming it: a share counted
// without a base is a number nobody can tell.
func TestFreshnessEndsWithTheErrorOfABaseWhoseDatabaseIsClosed(t *testing.T) {
	_, home, dsn, b, _ := ownBase(t, "closed")
	ctx := t.Context()
	open := teststore.BaseOpener(t, dsn)
	closed := func(ctx context.Context, database string) (store.Store, error) {
		if database == b.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	dark := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: closed})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := dark.Freshness(ctx, admin, time.Now())
	require.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "closed")
	assert.Nil(t, got)
}

// The bases' rows are bounded: the first FreshnessBases by share, the greatest first; a base beyond them is counted
// in the numbers and is not named. With no document the share is null — never a guessed 0 —, and no base is named.
func TestFreshnessBasesAreBoundedByShare(t *testing.T) {
	home, _, _ := teststore.StoreOnDB(t)
	counting := &freshCountingStore{Store: home}
	svc := New(counting, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	ctx := t.Context()
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}

	empty, err := svc.Freshness(ctx, admin, time.Now())
	require.NoError(t, err)
	assert.Nil(t, empty.Share, "no document: no share")
	assert.Equal(t, 0, empty.BasesTotal)
	assert.Empty(t, empty.Bases)
	raw, err := json.Marshal(empty)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"share":null,"bases":[],"bases_total":0`)

	// The base i holds i documents, the first of them stale: its share is 1/i, and no two are alike.
	past := time.Now().Add(-time.Hour)
	for i := 1; i <= FreshnessBases+2; i++ {
		b, err := home.UpsertBundle(ctx, fmt.Sprintf("base-%02d", i), fmt.Sprintf("Base %02d", i), "", "0.3", json.RawMessage(`{}`))
		require.NoError(t, err)
		for j := 1; j <= i; j++ {
			var after *time.Time
			if j == 1 {
				after = &past
			}
			sum := sha256.Sum256([]byte("body"))
			_, err := home.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: fmt.Sprintf("notes/%d", j), Type: "Note", Title: "a note",
				Status: "stable", StaleAfter: after, Content: "# a note", ContentHash: hex.EncodeToString(sum[:])}, b, "agent", store.WriteOptions{})
			require.NoError(t, err)
		}
	}
	got, err := svc.Freshness(ctx, admin, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 253, got.Documents)
	assert.Equal(t, 22, got.Stale)
	require.NotNil(t, got.Share)
	assert.Equal(t, 0.087, *got.Share, "four decimals at the most")
	assert.Equal(t, 22, got.BasesTotal, "every base with a document is counted")
	require.Len(t, got.Bases, FreshnessBases)
	assert.Equal(t, "base-01", got.Bases[0].Slug, "the greatest share first")
	assert.Equal(t, "Base 20", got.Bases[19].Title, "the base over its title")
	for i, b := range got.Bases {
		require.NotNil(t, b.Share, b.Slug)
		assert.Equal(t, i+1, b.Documents, b.Slug)
		assert.InDelta(t, 1/float64(i+1), *b.Share, 1e-4, b.Slug)
	}
	assert.Equal(t, 2, counting.freshness, "with the setting off the home's store alone answers, once a read")
	assert.Equal(t, 1, counting.registry, "the registry once for the names; never with no document to name")
}
