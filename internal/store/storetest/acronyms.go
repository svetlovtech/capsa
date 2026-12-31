package storetest

import (
	"testing"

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

		n, err := r.PutAcronyms(ctx, a.ID, "mcp.md", []store.AcronymPair{{Acronym: "mcp", LongForm: "Model Context Protocol"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		n, err = r.PutAcronyms(ctx, b.ID, "who.md", []store.AcronymPair{{Acronym: "who", LongForm: "World Health Organization"}, {Acronym: "mcp", LongForm: "Master of Ceremonies, Poorly"}})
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
		n, err = r.PutAcronyms(ctx, a.ID, "mcp.md", []store.AcronymPair{{Acronym: "mcp", LongForm: "Media Control Panel"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp"})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"mcp": {"Media Control Panel"}}, forms)

		n, err = r.PutAcronyms(ctx, a.ID, "mcp.md", nil)
		require.NoError(t, err)
		assert.Equal(t, 0, n, "no pairs: its rows go")
		forms, err = r.LongForms(ctx, []string{a.ID}, []string{"mcp"})
		require.NoError(t, err)
		assert.Empty(t, forms)
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(0), head, "a row is in no feed: the head stands")

		forms, err = r.LongForms(ctx, nil, nil)
		require.NoError(t, err)
		assert.Empty(t, forms, "no acronym asked is no statement")
	})

	t.Run("a pair twice is one row, and a bundle that does not stand is refused", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		a := seedBundle(t, r, "alpha")
		n, err := r.PutAcronyms(ctx, a.ID, "p.md", []store.AcronymPair{{Acronym: "api", LongForm: "Application Programming Interface"}, {Acronym: "api", LongForm: "Application Programming Interface"}})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		_, err = r.PutAcronyms(ctx, "no-such-bundle", "p.md", []store.AcronymPair{{Acronym: "api", LongForm: "x"}})
		require.Error(t, err, "the table's own rule: a foreign bundle is refused")
	})
}
