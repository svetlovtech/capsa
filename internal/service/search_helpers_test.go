package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/store"
)

// shortErr keeps a provider error to one short line: the fallback reason of
// a search and a log line never carry a provider's whole answer.
func TestShortErr(t *testing.T) {
	assert.Equal(t, "boom", shortErr(errors.New("boom")))
	assert.Equal(t, "first line", shortErr(errors.New("first line\nsecond line\nmore context: a secret")), "the first line only")
	assert.Equal(t, strings.Repeat("x", 160), shortErr(errors.New(strings.Repeat("x", 500))), "cut at 160 bytes")
}

// Terms are counted in runes, and so is the boost: a four-letter Cyrillic
// term is long enough to boost, a three-letter one is not.
func TestLexRerankCountsRunes(t *testing.T) {
	assert.Equal(t, []string{"aa", "ыы", "деплой"}, Terms("ы Aa ыы деплой"), "one-rune words are dropped, whatever their bytes; the rest lowercased in order")
	hits := diversify(lexOrder([]store.Hit{{ConceptID: 1, Text: "other", Score: 0.5}, {ConceptID: 2, Text: "про деплой", Score: 0.5}}, []string{"деплой"}), 5)
	assert.Equal(t, int64(2), hits[0].ConceptID, "boosted above an equal neighbour")
	assert.InDelta(t, 0.52, hits[0].Score, 1e-6)
	hits = diversify(lexOrder([]store.Hit{{ConceptID: 1, Text: "other", Score: 0.5}, {ConceptID: 2, Text: "про ыыы", Score: 0.5}}, []string{"ыыы"}), 5)
	assert.Equal(t, int64(1), hits[0].ConceptID, "three runes: no boost, the order stands")
	assert.Equal(t, float32(0.5), hits[1].Score)
	assert.Empty(t, lexOrder(nil, nil))
	assert.Empty(t, diversify(lexOrder(hits, nil), 0), "a limit of zero is zero")
}
