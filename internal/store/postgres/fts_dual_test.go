package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDualTermIsStemThenSurface: a word's two terms under the dual rule — the stem the normaliser makes to-day and
// its surface, the stemmer's input unstemmed — and one term where the two are the same word. A unit test: the
// normaliser alone, no server.
func TestDualTermIsStemThenSurface(t *testing.T) {
	for _, c := range []struct{ word, stem, surface string }{
		{"running", "run", "running"},                            // the stemmer changed the word: both stand
		{"jour", "jour", "jour"},                                 // the stem is the surface: once
		{"Universities", stemEN("universities"), "universities"}, // lower case, unstemmed
		{"Églises", "eglis", "eglises"},                          // the accent folded on the way to both
		{"Ёжиком", stemRU("ежиком"), "ежиком"},                   // ё → е on the way to both
		{"university", stemEN("university"), "university"},       // two words one stem joins: the surfaces tell them apart
		{"universal", stemEN("universal"), "universal"},
	} {
		want := c.stem
		if c.surface != c.stem {
			want += " " + c.surface
		}
		assert.Equal(t, want, dualTerm(c.word, normRuleFirstTitle), "the index's side: %s", c.word)
	}
	// A term is cut where the normaliser cuts it to-day, the dual rule adding nothing: an apostrophe, a case
	// boundary, a digit beside a letter.
	assert.Equal(t, "d accord", normWordsDual("d'accord", normRuleFirstTitle))
	assert.Equal(t, "run running d accord", normWordsDual("Running d'accord", normRuleFirstTitle))
	assert.Equal(t, "memori memory list", normWordsDual("memoryList", normRuleFirstTitle))
	assert.Equal(t, "bge 3", normWordsDual("bge3", normRuleFirstTitle))
	// A pair of Han characters is its own surface: the cut stands as it does to-day.
	assert.Equal(t, "公共 共图 图书 书馆", normWordsDual("公共图书馆", normRuleFirstTitle))
	// Under the rule before the stemmers, a word's stem is its lower-case self: one term, the words of to-day.
	assert.Equal(t, "running universities", normWordsDual("Running Universities", normRuleDigit))
	assert.Equal(t, "running universities", normWordsDualQuery("Running Universities", normRuleDigit))
}

// TestDualQueryTermAddsTheSurfaceOnce: the query's side asks a word by its stems — its own and, for a word of ASCII
// letters, its French and its Spanish — and by its surface, once, whatever the stems are.
func TestDualQueryTermAddsTheSurfaceOnce(t *testing.T) {
	got := strings.Fields(normWordsDualQuery("running universities", normRuleFirstTitle))
	require.Equal(t, "run", got[0], "its own stem first")
	// The surface is asked once, whether it comes as the surface or as the stem a French or a Spanish stemmer left.
	count := 0
	for _, s := range got {
		if s == "running" {
			count++
		}
	}
	assert.Equal(t, 1, count)
	assert.Equal(t, stemEN("universities"), strings.Fields(normWordsDualQuery("universities", normRuleFirstTitle))[0])
	assert.Contains(t, normWordsDualQuery("universities", normRuleFirstTitle), "universities")
	assert.Equal(t, normWordsBy("jour", normRuleFirstTitle), normWordsDualQuery("jour", normRuleFirstTitle), "a word whose stems hold its surface asks as to-day")
}
