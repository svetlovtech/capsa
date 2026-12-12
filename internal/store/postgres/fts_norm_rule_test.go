package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// underRule puts the store under another rule, as a start under it would leave it: until a statement says none
// does, a chunk is taken to wait.
func underRule(s *Store, rule NormRule) {
	s.normRule = rule
	s.normWaiting.Store(true)
}

// A base made by another rule waits for the pass again, and until the pass has reached it the word search reads a
// chunk's text — as it does a chunk with no normalised words. A write under a rule carries it, and the pass makes
// nothing again. The rule is taken before the normalisation is on; taken while it is on, a search asks again at
// once, for the answer that a chunk may wait stands until a statement says none does.
func TestABaseOfAnotherRuleIsMadeAgainAndReadThroughTheTextUntilThen(t *testing.T) {
	const (
		identifier = "memoryList"
		byParts    = "memory list"
		// otherCase is a word of the chunk in another form than it was written: found through the column alone.
		otherCase = "копией"
	)
	s, db := wordsStore(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	in := &store.Filter{BundleID: b.ID}
	paths := func(query string) []string {
		t.Helper()
		hits, err := s.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err)
		out := make([]string, len(hits))
		for i, h := range hits {
			out[i] = h.Path
		}
		return out
	}
	// ruleAndWords is the rule a concept's first chunk was made by and its text_norm.
	ruleAndWords := func(path string) (rule int16, words sql.NullString) {
		t.Helper()
		require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
			WHERE c.key = $1 AND k.ord = 0`, "kb/"+path).Scan(&rule, &words))
		return rule, words
	}
	pass := func(want int) {
		t.Helper()
		made, _, more, err := s.FillTextNorm(ctx, "", 100)
		require.NoError(t, err)
		assert.Equal(t, want, made)
		assert.False(t, more)
	}

	// The base, by the first rule: an identifier stays whole, and its parts find nothing.
	underRule(s, NormRuleWhole)
	s.SetNormalisedWords(true)
	writeNorm(t, s, b, "notes/one", "H", "Резервная копия: the tool "+identifier+" lists")
	rule, words := ruleAndWords("notes/one")
	assert.Equal(t, int16(NormRuleWhole), rule)
	assert.Contains(t, words.String, "memorylist")
	assert.Equal(t, []string{"notes/one"}, paths(otherCase), "the column is read")
	assert.Empty(t, paths(byParts))

	// The store's own rule: the base waits, and the search reads the text — the other form is not in it.
	underRule(s, NormRuleDigit)
	assert.True(t, s.normWaiting.Load(), "until a statement says none does, a chunk is taken to wait")
	assert.Empty(t, paths(otherCase), "a chunk waits: the text is read, as with the setting off")
	n, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "a base of another rule waits")
	pass(1)
	assert.False(t, s.normWaiting.Load())
	rule, words = ruleAndWords("notes/one")
	assert.Equal(t, int16(NormRuleDigit), rule)
	assert.Contains(t, words.String, byParts)
	assert.NotContains(t, words.String, "memorylist")
	assert.Equal(t, []string{"notes/one"}, paths(byParts), "found by its parts")
	assert.Equal(t, []string{"notes/one"}, paths(otherCase), "the column again")

	// A write under the rule carries it, and the pass makes nothing again.
	writeNorm(t, s, b, "notes/two", "H", "Резервная копия: "+identifier+" again")
	rule, words = ruleAndWords("notes/two")
	assert.Equal(t, int16(NormRuleDigit), rule)
	assert.Contains(t, words.String, byParts)
	n, err = s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
	pass(0)

	// A store under the first rule — the setting turned off — finds the base made by another: its search reads the
	// text, and its pass makes every chunk again, whole.
	underRule(s, NormRuleWhole)
	assert.Empty(t, paths(otherCase), "asked again under another rule: the text is read")
	assert.True(t, s.normWaiting.Load())
	pass(2)
	assert.False(t, s.normWaiting.Load())
	for _, path := range []string{"notes/one", "notes/two"} {
		rule, words = ruleAndWords(path)
		assert.Equal(t, int16(NormRuleWhole), rule, path)
		assert.Contains(t, words.String, "memorylist", path)
	}
	assert.Empty(t, paths(byParts))
	assert.ElementsMatch(t, []string{"notes/one", "notes/two"}, paths(otherCase))
}

// With the normalisation off the rule changes nothing: a write carries no normalised words, whatever the rule, and
// the search reads the text.
func TestTheRuleIsNothingWithTheNormalisationOff(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	underRule(s, NormRuleCase)
	s.SetNormalisedWords(false)
	writeNorm(t, s, b, "notes/one", "H", "the tool memoryList lists")
	var bare, rules int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE text_norm IS NULL), count(*) FILTER (WHERE norm_rule = 1)
		FROM chunks`).Scan(&bare, &rules))
	assert.Equal(t, 1, bare)
	assert.Equal(t, 1, rules, "nothing was made: the column's default stands")
	hits, err := s.SearchFTS(ctx, "memorylist", &store.Filter{BundleID: b.ID}, 10)
	require.NoError(t, err)
	assert.Len(t, hits, 1, "as written, through the text")
}
