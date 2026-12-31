package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// With the test server: the facets over a store, in every mode, and the token's restriction by base in them.
func TestSearchFacetsHoldTheTokensRestrictionInEveryMode(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeWrite)
	for slug, folder := range map[string]string{fixtureAlpha: "alpha", fixtureBeta: "beta"} {
		for _, name := range []string{"one", "two"} {
			_, _, err := svc.PutConcept(t.Context(), writer, slug, folder+"/"+name,
				"---\ntype: Playbook\n---\nДеплой "+slug+" идёт через ansible на "+name+".\n")
			require.NoError(t, err)
		}
	}
	_, err := svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)
	// The token reads alpha only: its facets count alpha's candidates alone, as its hits name them alone.
	_, reader, err := svc.tokens.CreateToken(t.Context(), "admin", "alpha-only", []string{store.ScopeRead}, []string{fixtureAlpha})
	require.NoError(t, err)
	for _, mode := range []string{modeHybrid, ModeWord, ModeVector} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: "деплой", Mode: mode, Facets: true})
		require.NoError(t, err, mode)
		require.NotEmpty(t, res.Hits, mode)
		require.NotNil(t, res.Facets, mode)
		assert.Equal(t, []Facet{{Key: "Playbook", N: 2}}, res.Facets.ByType, mode)
		assert.Equal(t, []Facet{{Key: "alpha", N: 2}}, res.Facets.ByFolder, mode)
	}
	// Not asked for: absent, and the answer is what it was.
	res, err := svc.Search(t.Context(), reader, &Query{Text: "деплой", Mode: ModeWord})
	require.NoError(t, err)
	assert.Nil(t, res.Facets)
}
