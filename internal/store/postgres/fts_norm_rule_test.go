package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// underRule puts the store under another rule, as a start under it would leave it: until a statement says none
// does, a chunk is taken to wait.
func underRule(s *Store, rule normRule) {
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
		// otherCase is a word of the chunk in another form than it was written: found through the column alone;
		// asWritten, the form the chunk holds: found through the text.
		otherCase = "копией"
		asWritten = "копия"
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
	underRule(s, normRuleWhole)
	s.SetNormalisedWords(true)
	writeNorm(t, s, b, "notes/one", "H", "Резервная копия: the tool "+identifier+" lists")
	rule, words := ruleAndWords("notes/one")
	assert.Equal(t, int16(normRuleWhole), rule)
	assert.Contains(t, words.String, "memorylist")
	assert.Equal(t, []string{"notes/one"}, paths(otherCase), "the column is read")
	assert.Empty(t, paths(byParts))

	// The store's own rule: the base waits, and the search reads the text — the other form is not in it.
	underRule(s, normRuleDigit)
	assert.True(t, s.normWaiting.Load(), "until a statement says none does, a chunk is taken to wait")
	assert.Empty(t, paths(otherCase), "a chunk waits: the text is read, as with the setting off")
	n, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "a base of another rule waits")
	pass(1)
	assert.False(t, s.normWaiting.Load())
	rule, words = ruleAndWords("notes/one")
	assert.Equal(t, int16(normRuleDigit), rule)
	assert.Contains(t, words.String, byParts)
	assert.NotContains(t, words.String, "memorylist")
	assert.Equal(t, []string{"notes/one"}, paths(byParts), "found by its parts")
	assert.Equal(t, []string{"notes/one"}, paths(otherCase), "the column again")

	// A write under the rule carries it, and the pass makes nothing again.
	writeNorm(t, s, b, "notes/two", "H", "Резервная копия: "+identifier+" again")
	rule, words = ruleAndWords("notes/two")
	assert.Equal(t, int16(normRuleDigit), rule)
	assert.Contains(t, words.String, byParts)
	n, err = s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
	pass(0)

	// A store on the first rule finds the base made by a newer rule: its search reads the text — a chunk of another
	// rule waits, a newer one too — and its pass leaves every chunk as the newer rule made them: an older binary
	// does not undo what a newer one wrote.
	underRule(s, normRuleWhole)
	assert.Empty(t, paths(otherCase), "asked again under another rule: the text is read")
	assert.True(t, s.normWaiting.Load())
	n, err = s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the search's count: a chunk of a newer rule waits too")
	pass(0)
	assert.True(t, s.normWaiting.Load(), "the pass made nothing: the chunks wait for the search as before")
	for _, path := range []string{"notes/one", "notes/two"} {
		rule, words = ruleAndWords(path)
		assert.Equal(t, int16(normRuleDigit), rule, path)
		assert.NotContains(t, words.String, "memorylist", path)
	}
	assert.Empty(t, paths(otherCase))
	assert.ElementsMatch(t, []string{"notes/one", "notes/two"}, paths(asWritten))
}

// With the normalisation off the rule changes nothing: a write carries no normalised words, whatever the rule, and
// the search reads the text.
func TestTheRuleIsNothingWithTheNormalisationOff(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	underRule(s, normRuleCase)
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

// The pass makes again a chunk without words and a chunk of an OLDER rule's, and leaves a chunk of a NEWER rule's as
// it is: its column and its rule stand as they were. The search's gate is not the pass's: a chunk of another rule
// waits — a newer one too — and while one stands the search reads the text as written, so a term is found as the
// chunk holds it and a form the normaliser joins is not. Here every search asks again.
func TestThePassMakesAgainAnOlderRulesChunkAndLeavesANewerRules(t *testing.T) {
	const (
		title = "Заголовок заметки"
		// titleWord is in the title alone: among the words of the first chunk under the store's rule alone.
		titleWord = "заметки"
		// asWritten is a word of the text in the form the chunk holds it: found through the text.
		asWritten = "единственной"
	)
	// after is a rule above the store's, as the next one will be: the words it makes are the store's here.
	const after = normRuleFirstTitle + 1
	for _, tc := range []struct {
		name string
		rule normRule
		// made is what the pass makes again; count what waits for the search — another rule's chunk, a newer one too;
		// waiting whether the search reads the text after the pass.
		made    int
		count   int
		waiting bool
	}{
		{name: "the rule before", rule: normRuleFirstTitle - 1, made: 1, count: 1},
		{name: "the store's rule", rule: normRuleFirstTitle},
		{name: "a rule after the store's", rule: after, count: 1, waiting: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, db := wordsStore(t)
			s.normRefresh = 0
			s.SetNormalisedWords(true)
			b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			in := &store.Filter{BundleID: b.ID}
			titledWrite(t, s, b, "notes/one", title, "Заголовок", "Текст единственной секции.")
			// The chunk as the case's rule made it: the words of the heading and the text alone before the store's rule
			// — the title came with it —, and with the title from it on.
			words := normChunkText("", "Заголовок", "Текст единственной секции.", firstChunkOrd, tc.rule)
			if tc.rule >= normRuleFirstTitle {
				words = normChunkText(title, "Заголовок", "Текст единственной секции.", firstChunkOrd, tc.rule)
			}
			_, err = db.ExecContext(ctx, `UPDATE chunks k SET text_norm = $1, norm_rule = $2
				FROM concepts c WHERE c.id = k.concept_id AND c.key = 'kb/notes/one'`, words, int16(tc.rule))
			require.NoError(t, err)
			// chunk is the row's rule and words.
			chunk := func() (int16, string) {
				t.Helper()
				var rule int16
				var w sql.NullString
				require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
					WHERE c.key = 'kb/notes/one' AND k.ord = 0`).Scan(&rule, &w))
				return rule, w.String
			}
			// found is whether the search answers the concept to a term.
			found := func(query string) bool {
				t.Helper()
				hits, err := s.SearchFTS(ctx, query, in, 10)
				require.NoError(t, err)
				return len(hits) == 1 && hits[0].Path == "notes/one"
			}
			wantRule, wantWords := int16(tc.rule), words
			if tc.made > 0 {
				wantRule, wantWords = int16(normRuleFirstTitle), normChunkText(title, "Заголовок", "Текст единственной секции.", firstChunkOrd, normRuleFirstTitle)
			}

			n, err := s.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.count, n, "the search's count: a chunk of another rule waits, a newer one too")
			made, _, more, err := s.FillTextNorm(ctx, "", 100)
			require.NoError(t, err)
			assert.Equal(t, tc.made, made, "the pass's count")
			assert.False(t, more)
			assert.Equal(t, tc.waiting, s.normWaiting.Load(), "the pass's end asked the search's question")
			rule, w := chunk()
			assert.Equal(t, wantRule, rule)
			assert.Equal(t, wantWords, w)
			assert.Equal(t, !tc.waiting, found(titleWord), "the title's word: through the column alone")
			assert.True(t, found(asWritten), "as written: through the text, and through the column")
			if tc.waiting {
				n, err = s.CountChunksWithoutNorm(ctx)
				require.NoError(t, err)
				assert.Equal(t, 1, n, "a newer rule's chunk is counted, and is never made again")
			}
		})
	}
}

// Two binaries over one database — a rolling move from the rule before to the store's — no longer undo each other's
// words. The newer's pass makes the older's chunks and the older's leaves the newer's as they are: the base converges
// to the newer rule whichever pass runs first, and stays there while both run on — a write under the older binary
// gives its chunk the older rule's words, and the newer's next pass takes them again. The older's count still says
// the newer's chunks wait: it is the search's count, by which it reads their text, and its pass makes nothing.
func TestTwoRulesOverOneDatabaseConvergeToTheNewer(t *testing.T) {
	const (
		heading = "Руководство"
		text    = "Текст документа не повторяет название."
		before  = normRuleFirstTitle - 1
	)
	for _, tc := range []struct {
		name       string
		newerFirst bool
	}{
		{name: "the newer pass, then the older", newerFirst: true},
		{name: "the older pass, then the newer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			newer, db := wordsStore(t)
			older, err := New(ctx, db)
			require.NoError(t, err)
			underRule(older, before)
			older.SetNormalisedWords(true)
			newer.SetNormalisedWords(true)
			b, err := older.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			// rows is every chunk's rule and then its words, in the order of the concepts' keys.
			rows := func() (rules []int16, words []string) {
				t.Helper()
				r, err := db.QueryContext(ctx, `SELECT k.norm_rule, COALESCE(k.text_norm, '') FROM chunks k
					JOIN concepts c ON c.id = k.concept_id ORDER BY c.key, k.ord`)
				require.NoError(t, err)
				defer func() { _ = r.Close() }()
				for r.Next() {
					var rule int16
					var w string
					require.NoError(t, r.Scan(&rule, &w))
					rules, words = append(rules, rule), append(words, w)
				}
				require.NoError(t, r.Err())
				return rules, words
			}
			// base is the rule and the words of every concept's one chunk of the paths, in their order, as the rule
			// given made them.
			base := func(paths []string, rule normRule) (rules []int16, words []string) {
				rules, words = make([]int16, 0, len(paths)), make([]string, 0, len(paths))
				for _, path := range paths {
					rules = append(rules, int16(rule))
					words = append(words, normChunkText("Название "+path, heading, text, firstChunkOrd, rule))
				}
				return rules, words
			}
			// pass runs a whole pass of the store given and answers what it made.
			pass := func(s *Store) int {
				t.Helper()
				made, _, more, err := s.FillTextNorm(ctx, "", 100)
				require.NoError(t, err)
				assert.False(t, more)
				return made
			}
			// both runs the two passes in the case's order; newerMade is what the newer's makes meanwhile.
			both := func(newerMade int) {
				t.Helper()
				first, second := older, newer
				if tc.newerFirst {
					first, second = newer, older
				}
				for _, s := range []*Store{first, second} {
					if s == newer {
						assert.Equal(t, newerMade, pass(s), "the newer pass makes the older's chunks alone")
						continue
					}
					assert.Zero(t, pass(s), "the older pass leaves the newer's as they are")
				}
			}
			paths := []string{"notes/one", "notes/two"}
			for _, path := range paths {
				titledWrite(t, older, b, path, "Название "+path, heading, text)
			}
			wantRules, wantWords := base(paths, before)
			rules, words := rows()
			require.Equal(t, wantRules, rules, "the base is the older rule's")
			require.Equal(t, wantWords, words)

			// The newer's pass makes the base; the older's makes nothing, before it or after it; a second pass of each
			// moves nothing.
			both(2)
			both(0)
			wantRules, wantWords = base(paths, normRuleFirstTitle)
			rules, words = rows()
			assert.Equal(t, wantRules, rules)
			assert.Equal(t, wantWords, words)

			// A write under the older binary: its chunk carries the older rule's words, and the newer's pass takes them
			// again — the base converges to the newer rule and never flips back.
			titledWrite(t, older, b, "notes/three", "Название notes/three", heading, text)
			both(1)
			both(0)
			wantRules, wantWords = base([]string{"notes/one", "notes/three", "notes/two"}, normRuleFirstTitle) // the order of the keys
			rules, words = rows()
			assert.Equal(t, wantRules, rules)
			assert.Equal(t, wantWords, words)
			n, err := newer.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			assert.Zero(t, n, "the newer's count")
			assert.False(t, newer.normWaiting.Load())
			n, err = older.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			assert.Equal(t, 3, n, "the older's count is the search's: a chunk of a newer rule waits, and reads its text")
			assert.True(t, older.normWaiting.Load())
		})
	}
}

// The nearest words ask of the chunks of the store's rule alone: the query is made by that rule, and a chunk whose
// words another rule made waits for the pass, as aChunkWaits counts it, whatever its words hold. A chunk of an
// older rule is not scored while it waits — its words populated — and is once the pass has made it again; a chunk
// of the store's rule is scored always; a chunk of a newer rule is never scored, and the pass leaves it as it is.
func TestTheNearestWordsAskOfTheChunksOfTheStoresRuleAlone(t *testing.T) {
	const (
		title   = "Резервные копии"
		heading = "Backups"
		text    = "Nightly backup of the database"
		// off is a word of the text one letter off: the word search matches a word whole, the nearest words find it.
		off = "backp"
		// after is a rule above the store's, as the next one will be: the words it makes are the store's here.
		after = normRuleFirstTitle + 1
	)
	for _, tc := range []struct {
		name string
		rule normRule
		// made is what the pass makes again; near is whether the chunk is among the nearest words before the pass,
		// and then after it.
		made       int
		near, then bool
	}{
		{name: "the rule before", rule: normRuleFirstTitle - 1, made: 1, then: true},
		{name: "the store's rule", rule: normRuleFirstTitle, near: true, then: true},
		{name: "a rule after the store's", rule: after},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, db := wordsStore(t)
			b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			in := &store.Filter{BundleID: b.ID}
			// The chunk is written under the case's rule — its words are made by it —, and the store stands under
			// its own rule again, as a start under it finds the base: the chunk waits.
			underRule(s, tc.rule)
			s.SetNormalisedWords(true)
			titledWrite(t, s, b, "notes/backup", title, heading, text)
			underRule(s, normRuleFirstTitle)
			// chunk is the row's rule and whether its words stand populated.
			chunk := func() (rule int16, populated bool) {
				t.Helper()
				var words sql.NullString
				require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
					WHERE c.key = 'kb/notes/backup' AND k.ord = 0`).Scan(&rule, &words))
				return rule, words.Valid && words.String != ""
			}
			// near is whether the chunk is among the nearest words of the query.
			near := func() bool {
				t.Helper()
				hits, err := s.SearchSimilar(ctx, off, in)
				require.NoError(t, err)
				return len(hits) == 1 && hits[0].Path == "notes/backup"
			}

			rule, populated := chunk()
			assert.Equal(t, int16(tc.rule), rule, "written under the case's rule")
			assert.True(t, populated, "its words stand populated")
			assert.Equal(t, tc.near, near(), "before the pass: a chunk of another rule waits, and is not scored")

			n, err := s.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			want := 0
			if tc.rule != normRuleFirstTitle {
				want = 1
			}
			assert.Equal(t, want, n, "the search's count: a chunk of another rule waits, a newer one too")
			made, _, more, err := s.FillTextNorm(ctx, "", 100)
			require.NoError(t, err)
			assert.Equal(t, tc.made, made, "the pass's count")
			assert.False(t, more)

			rule, populated = chunk()
			wantRule := int16(tc.rule)
			if tc.made > 0 {
				wantRule = int16(normRuleFirstTitle)
			}
			assert.Equal(t, wantRule, rule)
			assert.True(t, populated, "its words stand populated: made again by the store's rule, or left as they were")
			assert.Equal(t, tc.then, near(), "after the pass: scored under the store's rule alone")
		})
	}
}

// A concept restored from the trash gets the store's words in the restore's own transaction. Its chunks carry into
// the trash the words of whatever rule stood when they were written — the pass never reads a concept there — and
// brought back as they were, a chunk of another rule's words would wait from the commit: the word search of the whole
// database would read a text until the pass reached the concept. After the restore the chunks carry the store's rule
// and its words, with no pass run: a word of the title — in the column alone under the store's rule — is found, and
// the count of the chunks without words is the same before the restore, in the trash, and after it. A chunk of a
// newer rule's takes the store's words too: a concept brought back never carries the words of another rule.
func TestARestoredConceptGetsTheStoresWords(t *testing.T) {
	const (
		title   = "Заголовок заметки"
		heading = "Заголовок"
		text    = "Текст единственной секции."
		// titleWord is in the title alone: found through the column alone under the store's rule, and under the rule
		// before — made without the title — by no road.
		titleWord = "заметки"
		// after is a rule above the store's, as the next one will be: the words it makes are the store's here.
		after = normRuleFirstTitle + 1
	)
	for _, tc := range []struct {
		name string
		rule normRule
		// waits is whether the chunk waits for the search before the trash, written under the case's rule: another
		// rule's — a newer one too —, and then the text is read and the title's word is not found.
		waits bool
	}{
		{name: "the rule before", rule: normRuleFirstTitle - 1, waits: true},
		{name: "the store's rule", rule: normRuleFirstTitle},
		{name: "a rule after the store's", rule: after, waits: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, db := wordsStore(t)
			// The answer would stand for an hour: after the restore the search asks again by the commit's own expiry.
			s.normRefresh = time.Hour
			b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			in := &store.Filter{BundleID: b.ID}
			// chunk is the first chunk's rule and words.
			chunk := func() (int16, string) {
				t.Helper()
				var rule int16
				var w sql.NullString
				require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
					WHERE c.key = 'kb/notes/one' AND k.ord = 0`).Scan(&rule, &w))
				return rule, w.String
			}
			// count asks the search's question — the chunks that wait — and the answer it keeps.
			count := func() int {
				t.Helper()
				n, err := s.CountChunksWithoutNorm(ctx)
				require.NoError(t, err)
				assert.False(t, s.normWaiting.Load(), "no chunk waits for the search")
				return n
			}
			// found is whether the word search answers the concept to the title's word.
			found := func() bool {
				t.Helper()
				hits, err := s.SearchFTS(ctx, titleWord, in, 10)
				require.NoError(t, err)
				return len(hits) == 1 && hits[0].Path == "notes/one"
			}
			// The chunk is written under the case's rule — its words are made by it —, and the store stands under its own
			// rule again, as a start under it finds the base.
			underRule(s, tc.rule)
			s.SetNormalisedWords(true)
			titledWrite(t, s, b, "notes/one", title, heading, text)
			underRule(s, normRuleFirstTitle)
			rule, _ := chunk()
			require.Equal(t, int16(tc.rule), rule, "written under the case's rule")
			n, err := s.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			if tc.waits {
				assert.Equal(t, 1, n, "before the trash: a chunk of another rule waits")
				assert.True(t, s.normWaiting.Load())
			} else {
				assert.Zero(t, n)
			}
			assert.Equal(t, !tc.waits, found(), "before the trash: through the column alone, or not while the chunk waits")

			// In the trash the chunk is nobody's to make: no chunk waits, and the answer stands.
			_, err = s.TrashConcept(ctx, b.ID, "notes/one", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
			require.NoError(t, err)
			assert.Zero(t, count(), "in the trash")

			_, err = s.RestoreConcept(ctx, b.ID, "notes/one", store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptRestore})
			require.NoError(t, err)
			assert.Zero(t, s.normChecked.Load(), "the commit that brings the concept back expires the answer")
			rule, words := chunk()
			assert.Equal(t, int16(normRuleFirstTitle), rule, "the store's rule at once, no pass run")
			assert.Equal(t, normChunkText(title, heading, text, firstChunkOrd, normRuleFirstTitle), words)
			assert.Zero(t, count(), "after the restore: the count of the trash's")
			assert.True(t, found(), "the title's word, through the column alone")
			made, _, more, err := s.FillTextNorm(ctx, "", 100)
			require.NoError(t, err)
			assert.Zero(t, made, "the pass has nothing to make")
			assert.False(t, more)
		})
	}
}

// With the normalisation off the restore writes nothing to a chunk's words, as no write does: the words the concept
// was deleted under stand as they were, under their rule, and the restore answers no error.
func TestARestoredConceptKeepsItsWordsWithTheNormalisationOff(t *testing.T) {
	const before = normRuleFirstTitle - 1
	s, db := wordsStore(t)
	ctx := t.Context()
	// Written with the setting on, under the rule before the store's: the chunk carries that rule's words.
	underRule(s, before)
	s.SetNormalisedWords(true)
	b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	titledWrite(t, s, b, "notes/one", "Заголовок заметки", "Заголовок", "Текст единственной секции.")
	_, err = s.TrashConcept(ctx, b.ID, "notes/one", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	s.SetNormalisedWords(false)
	// chunk is the first chunk's rule and words.
	chunk := func() (int16, string) {
		t.Helper()
		var rule int16
		var w sql.NullString
		require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
			WHERE c.key = 'kb/notes/one' AND k.ord = 0`).Scan(&rule, &w))
		return rule, w.String
	}
	rule, words := chunk()
	require.Equal(t, int16(before), rule, "written under the rule before")
	require.NotEmpty(t, words)

	_, err = s.RestoreConcept(ctx, b.ID, "notes/one", store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptRestore})
	require.NoError(t, err)
	after, afterWords := chunk()
	assert.Equal(t, rule, after, "the rule it was deleted under")
	assert.Equal(t, words, afterWords, "the words it was deleted under")
}
