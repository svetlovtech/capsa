package storetest

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Acronyms is the suite of the table of the acronyms, through the store.
func Acronyms(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("a concept's pairs replace its pairs, and are read under the restriction", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		a := seedBundle(t, r, "alpha")
		b := seedBundle(t, r, "beta")
		mcp := seedConcept(t, r, a, &concept{path: "mcp.md", typ: "Concept", title: "MCP", content: "The Model Context Protocol (MCP)"})
		who := seedConcept(t, r, b, &concept{path: "who.md", typ: "Concept", title: "WHO", content: "WHO (World Health Organization)"})

		n, err := r.PutAcronyms(ctx, a.ID, "mcp.md", mcp.Version, []store.AcronymPair{{Acronym: "mcp", LongForm: "Model Context Protocol"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		n, err = r.PutAcronyms(ctx, b.ID, "who.md", who.Version, []store.AcronymPair{{Acronym: "who", LongForm: "World Health Organization"}, {Acronym: "mcp", LongForm: "Master of Ceremonies, Poorly"}})
		require.NoError(t, err)
		assert.Equal(t, 2, n)

		forms, err := r.LongForms(ctx, nil, []string{"mcp", "who", "nobody"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"mcp": {"Model Context Protocol", "Master of Ceremonies, Poorly"}, "who": {"World Health Organization"}}, forms,
			"every bundle's, by path then by the long form; an acronym nobody gave is absent")

		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp", "who"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"mcp": {"Model Context Protocol"}}, forms, "a restricted read sees its bundle's alone")

		// The concept's write replaces its rows: a pair it no longer holds goes.
		n, err = r.PutAcronyms(ctx, a.ID, "mcp.md", mcp.Version, []store.AcronymPair{{Acronym: "mcp", LongForm: "Media Control Panel"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"mcp": {"Media Control Panel"}}, forms)

		// A concept in the trash: its pairs are answered no more, and come back with it.
		_, err = r.TrashConcept(ctx, a.ID, "mcp.md", store.WriteOptions{ExpectedVersion: mcp.Version},
			store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
		require.NoError(t, err)
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp"})
		require.NoError(t, err)
		assert.Empty(t, forms, "a pair of a concept in the trash is not answered")
		_, err = r.PutAcronyms(ctx, a.ID, "mcp.md", mcp.Version, nil)
		require.ErrorIs(t, err, store.ErrNotFound, "a concept in the trash is as unknown, on this door as on every one")
		restored, err := r.RestoreConcept(ctx, a.ID, "mcp.md", store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptRestore})
		require.NoError(t, err)
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"mcp": {"Media Control Panel"}}, forms)

		n, err = r.PutAcronyms(ctx, a.ID, "mcp.md", restored.Version, nil)
		require.NoError(t, err)
		assert.Equal(t, 0, n, "no pairs: its rows go")
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp"})
		require.NoError(t, err)
		assert.Empty(t, forms)
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Greater(t, head, int64(0), "the trash and the restore wrote their rows")
		forms, err = r.LongForms(ctx, nil, nil)
		require.NoError(t, err)
		assert.Empty(t, forms, "no acronym asked is no statement")
	})

	t.Run("a pair twice is one row, a write overtaken is passed by, and a bundle that does not stand is refused", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		a := seedBundle(t, r, "alpha")
		p := seedConcept(t, r, a, &concept{path: "p.md", typ: "Concept", title: "P", content: "The API"})
		n, err := r.PutAcronyms(ctx, a.ID, "p.md", p.Version, []store.AcronymPair{{Acronym: "api", LongForm: "Application Programming Interface"}, {Acronym: "api", LongForm: "Application Programming Interface"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)

		// The concept is written again — its version grows — and a write of the pairs of the text read before it
		// is passed by: what the newer write left stands.
		newer := seedConcept(t, r, a, &concept{path: "p.md", typ: "Concept", title: "P", content: "The API, again"})
		require.Greater(t, newer.Version, p.Version)
		n, err = r.PutAcronyms(ctx, a.ID, "p.md", p.Version, []store.AcronymPair{{Acronym: "api", LongForm: "Another Phrase Entirely"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n, "passed by: the count is of what stands")
		forms, err := r.LongForms(ctx, []string{a.ID}, []string{"api"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"api": {"Application Programming Interface"}}, forms, "the pairs of the version read before the write did not land over it")

		_, err = r.PutAcronyms(ctx, "no-such-bundle", "p.md", p.Version, []store.AcronymPair{{Acronym: "api", LongForm: "x"}})
		require.True(t, errors.Is(err, store.ErrNotFound), "a bundle that does not stand has no concept: unknown, as a missing row")

		// A concept purged for good takes its rows with it: they hang under the bundle, and a concept written at the
		// path later would answer them.
		_, err = r.TrashConcept(ctx, a.ID, "p.md", store.WriteOptions{ExpectedVersion: newer.Version},
			store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
		require.NoError(t, err)
		purged, err := r.PurgeTrash(ctx, time.Now().Add(time.Hour), 10, store.AuditRow{Actor: "worker", Action: store.ActionConceptPurge})
		require.NoError(t, err)
		assert.Equal(t, int64(1), purged.Gone)
		assert.Zero(t, purged.Held)
		assert.False(t, purged.More)
		rows, err := r.CountBaseRows(ctx, a.ID)
		require.NoError(t, err)
		assert.Zero(t, rows["acronyms"], "the purged concept's pairs are gone")
	})

	t.Run("two writes of one concept's pairs both land, and a long form of any length lands", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		a := seedBundle(t, r, "alpha")
		// A path and a long form that together would be past the index's bound on a row, were the long form in the
		// key whole: the key stands its digest.
		at := "deep/" + strings.Repeat("p", 1500) + ".md"
		p := seedConcept(t, r, a, &concept{path: at, typ: "Concept", title: "P", content: "The API"})
		words := make([]string, 11)
		for i := range words {
			words[i] = strings.Repeat(string(rune('a'+i)), 128)
		}
		long := strings.Join(words, " ")
		n, err := r.PutAcronyms(ctx, a.ID, at, p.Version, []store.AcronymPair{{Acronym: "api", LongForm: long}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		forms, err := r.LongForms(ctx, []string{a.ID}, []string{"api"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"api": {long}}, forms, "the row keeps the long form as it was written")

		// Two writes of one concept at one version, begun together: both land, one behind the other, and one row stands.
		forms2 := []string{"Application Programming Interface", "Another Phrase Entirely"}
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, len(forms2))
		for i, form := range forms2 {
			wg.Go(func() {
				<-start
				_, errs[i] = r.PutAcronyms(ctx, a.ID, at, p.Version, []store.AcronymPair{{Acronym: "api", LongForm: form}})
			})
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			require.NoError(t, err, "a write of the pairs is never refused by the one beside it")
		}
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"api"})
		require.NoError(t, err)
		require.Len(t, forms["api"], 1, "the write that stood second replaced the first's row")
		assert.Contains(t, forms2, forms["api"][0])
	})
}
