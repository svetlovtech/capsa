package service

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// A query has a bound, in characters as the tool's schema counts them and
// before any space is trimmed. Over it the search is refused before anything
// is embedded: the service stands behind the schema, for the two HTTP routes
// and for a caller of its own. The repository is nil, so a search that went
// past the check would not reach a provider to count.
func TestSearchRefusesAQueryOverItsBound(t *testing.T) {
	provider := &countingProvider{Provider: embed.NewFake(store.VectorDim)}
	svc := New(nil, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	reader := &store.Token{Scopes: []string{store.ScopeRead}}
	for _, c := range []struct{ name, text string }{
		{"one character over", strings.Repeat("a", MaxQueryRunes+1)},
		{"two bytes a character, counted once", strings.Repeat("я", MaxQueryRunes+1)},
		{"the space trimming would take", " " + strings.Repeat("a", MaxQueryRunes) + " "},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, mode := range []string{ModeHybrid, ModeVector, ModeWord} {
				_, err := svc.Search(t.Context(), reader, &Query{Text: c.text, Mode: mode})
				require.ErrorIs(t, err, ErrQueryTooLong, mode)
				assert.Equal(t, 1, strings.Count(err.Error(), "characters"), "the error names the bound and the count")
				assert.Less(t, len(err.Error()), 80, "and never the query")
			}
		})
	}
	assert.Empty(t, provider.calls, "nothing is embedded")

	// At the bound a query is searched with, in either script.
	for _, text := range []string{strings.Repeat("a", MaxQueryRunes), strings.Repeat("я", MaxQueryRunes)} {
		kept, err := (&Query{Text: text}).textOf()
		require.NoError(t, err)
		assert.Equal(t, text, kept)
	}
}
