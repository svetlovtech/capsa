package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// A query has a bound, in characters as the schema counted them when it
// carried the bound. Over it the query is cut to its first MaxQueryRunes
// characters, never inside a rune, and the answer names the length it had;
// nothing is refused by the bound. A query of nothing but space is refused as
// before, over the bound as under it.
func TestSearchCutsAQueryOverItsBound(t *testing.T) {
	for _, c := range []struct{ name, text string }{
		{"one character over", strings.Repeat("a", MaxQueryRunes+1)},
		{"two bytes a character, counted once", strings.Repeat("я", MaxQueryRunes+1)},
		{"a two-byte rune at the cut", strings.Repeat("a", MaxQueryRunes) + "ы"},
		{"the space trimming takes its edges", " " + strings.Repeat("a", MaxQueryRunes+2) + " "},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, cutFrom, err := (&Query{Text: c.text}).textOf()
			require.NoError(t, err)
			require.True(t, utf8.ValidString(text), "the cut is at a character boundary")
			// The bound cuts what was given, the trim takes its edges after: the search's text is
			// the trimmed cut, never longer than the bound.
			assert.Equal(t, strings.TrimSpace(cutToRunes(c.text, MaxQueryRunes)), text, "both legs are asked with the trimmed cut text")
			assert.LessOrEqual(t, utf8.RuneCountInString(text), MaxQueryRunes)
			assert.Equal(t, utf8.RuneCountInString(c.text), cutFrom, "the answer will name the length the query had")
			assert.Equal(t, strings.TrimSpace(text), text)
		})
	}

	// A query of nothing but space is refused, and an unknown mode with it.
	for _, text := range []string{"", "   ", strings.Repeat(" ", MaxQueryRunes+1)} {
		_, _, err := (&Query{Text: text}).textOf()
		assert.ErrorIs(t, err, ErrInvalidQuery)
	}
	_, _, err := (&Query{Text: "deploy", Mode: "both"}).textOf()
	assert.ErrorIs(t, err, ErrInvalidMode)

	// At the bound a query is searched whole, in either script, and names no cut.
	for _, text := range []string{strings.Repeat("a", MaxQueryRunes), strings.Repeat("я", MaxQueryRunes)} {
		kept, cutFrom, err := (&Query{Text: text}).textOf()
		require.NoError(t, err)
		assert.Equal(t, text, kept)
		assert.Zero(t, cutFrom)
	}
}

// A search answers a query over the bound with hits and the length the query
// had, and asks the provider with the cut text — a smaller request than the
// refusal let through. One at the bound answers without the field.
func TestASearchAnswersTheCut(t *testing.T) {
	provider := &countingProvider{Provider: embedtest.NewFake(store.VectorDim)}
	svc, _ := newService(t, provider)
	reader := token(t, svc, store.ScopeRead)

	over := "deploy " + strings.Repeat("ы", MaxQueryRunes)
	res, err := svc.Search(t.Context(), reader, &Query{Text: over})
	require.NoError(t, err)
	assert.Equal(t, len([]rune(over)), res.QueryRunes, "the answer names the length the query had")
	require.Len(t, provider.calls, 1, "the provider is asked once")
	asked := provider.calls[0][0]
	require.True(t, utf8.ValidString(asked), "the cut is at a character boundary")
	assert.Equal(t, cutToRunes(over, MaxQueryRunes), asked, "the provider sees the first 8,192 characters")

	res, err = svc.Search(t.Context(), reader, &Query{Text: strings.Repeat("a", MaxQueryRunes)})
	require.NoError(t, err)
	assert.Zero(t, res.QueryRunes, "a query at the bound names no cut")
}
