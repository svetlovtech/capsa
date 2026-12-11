package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// The word search's normalisation (CAPSA_FTS_NORM, on by default). The word search indexes without stemming and
// names no language, so a Russian question in another case than the document finds it by the luck of an exact form.
// With the setting on, a chunk's normalised heading and text stand in text_norm, under a BM25 index of its own, and
// the word search asks of that column, the query made by the same normaliser — once no chunk of the database
// waits for its column: a chunk written while the setting was off is found through its text until the pass has
// reached it, so no search finds less than it did before the setting came on. Nothing here calls a model, and with
// the setting off nothing of this is on any path.

// normChunkText is the text_norm of a chunk: its heading and its text, normalised by a rule. The heading is in it, although
// the index over text never held it: the index over text_norm is this column's own.
func normChunkText(heading, text string, rule NormRule) string {
	return normWordsBy(heading+"\n"+text, rule)
}

// isTermRune reports whether a rune continues a term: a letter or a digit.
func isTermRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// NormRule is the rule the normalised words are made by. A chunk's text_norm is made by one, the column
// norm_rule says which, and the store asks it before its word search reads that column: a base made by another
// rule is made again by the pass, and until then the search reads a chunk's text. The zero value is no rule: a
// write carries no normalised words at all.
type NormRule int16

const (
	// NormRuleWhole leaves an identifier whole: a term is a run of letters or digits, and the word search's
	// own tokeniser splits a Latin identifier as it does a chunk's text. It is the rule of every base made before
	// the rule was recorded.
	NormRuleWhole NormRule = 1 + iota
	// NormRuleCase cuts an identifier at its case boundaries: memoryList, HTTPServer, 404Error.
	NormRuleCase
	// NormRuleDigit is NormRuleCase, and a digit beside a letter is a boundary too: bge3, E4021.
	NormRuleDigit
)

// normWordsBy normalises a text by a rule: a term is a run of letters or digits and everything else separates
// terms — cut where the rule says a term is two (termEnd) — and each term is normalised by normTerm. The terms
// are joined by one space, which is all that tokeniser needs. Nothing is allocated but the result.
func normWordsBy(text string, rule NormRule) string {
	var b strings.Builder
	b.Grow(len(text))
	for text != "" {
		r, size := utf8.DecodeRuneInString(text)
		if !isTermRune(r) {
			text = text[size:]
			continue
		}
		end := size
		for end < len(text) {
			r, size = utf8.DecodeRuneInString(text[end:])
			if !isTermRune(r) {
				break
			}
			end += size
		}
		for run, start := text[:end], 0; start < len(run); {
			next := start + termEnd(run[start:], rule)
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(normTerm(run[start:next]))
			start = next
		}
		text = text[end:]
	}
	return b.String()
}

// termEnd is the length of the first term of a run of term runes: the whole run when the rule cuts nothing in
// it. A cut is before an upper-case letter that follows a lower-case letter or a digit, before the last
// capital of a run of capitals that two lower-case letters follow at least — a run of capitals stays one term,
// at the end of a word and before the one letter of a plural (APIs) — and, under normRuleDigit, where a digit
// and a letter meet. The first letter is never cut.
func termEnd(part string, rule NormRule) int {
	if rule == NormRuleWhole {
		return len(part)
	}
	var before, prev rune
	for i, r := range part {
		if i > 0 {
			rest := part[i+utf8.RuneLen(r):]
			next, width := utf8.DecodeRuneInString(rest)
			next2, _ := utf8.DecodeRuneInString(rest[width:])
			if isCut(rule, before, prev, r, next, next2) {
				return i
			}
		}
		before, prev = prev, r
	}
	return len(part)
}

// isCut says whether a term is cut before r, which follows prev — before is the rune before prev, and zero
// when prev is the term's first letter — and is followed by next and next2, zero at the term's end.
func isCut(rule NormRule, before, prev, r, next, next2 rune) bool {
	switch {
	case unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
		return true // memoryList, 404Error
	case unicode.IsUpper(r) && unicode.IsUpper(prev) && before != 0 && unicode.IsLower(next) && unicode.IsLower(next2):
		return true // HTTPServer, JSONParser: the last capital of a run begins a word
	case rule == NormRuleDigit && unicode.IsDigit(r) != unicode.IsDigit(prev):
		return true // bge3, E4021
	}
	return false
}

// normTerm normalises one term.
func normTerm(term string) string {
	t := strings.ToLower(term)
	cyrillic := true
	for _, r := range t {
		if !unicode.Is(unicode.Cyrillic, r) {
			cyrillic = false
			break
		}
	}
	if !cyrillic {
		return t
	}
	return stemRU(strings.ReplaceAll(t, "ё", "е"))
}

// stemRU reduces a Russian word — lower case, Cyrillic letters only — to
// the stem its inflections share, as the published Snowball Russian stemmer
// does, in its order of steps, with tables of its own: an ending is cut only
// after the first vowel (the RV region). A word with no vowel, or with
// nothing after its first one, is left as it is.
//
// A stem is not a lemma: forms of one word may keep two stems (a fleeting
// vowel: "решает" and "решил"), and two words may share one; the word
// search weighs what it finds. Unlike the Snowball stemmer, "делал" and
// "делает" meet, "журнал" and "журнала" keep one stem, "сделан" and
// "сделала" too, and the bare perfective `в` is not cut — it took the
// `-ов` of a genitive plural for a gerund.
func stemRU(w string) string {
	rv := rvOf(w)
	if rv < 0 || rv >= len(w) {
		return w
	}
	s := cutOne(w, rv, derivational)
	if end := cutEnding(s, rv, perfective); end >= 0 {
		s = s[:end]
	} else {
		s = cutAfterPerfective(s, rv)
	}
	return trimTail(s, rv)
}

// rvOf is where a word's RV region begins: after its first vowel, or -1 when
// it has none.
func rvOf(w string) int {
	for i, r := range w {
		if isRUVowel(r) {
			return i + utf8.RuneLen(r)
		}
	}
	return -1
}

// cutOne strips the longest of a table's endings that s ends with, when one
// lies whole after the first vowel; otherwise s is returned as it is.
func cutOne(s string, rv int, endings []string) string {
	if end := cutEnding(s, rv, endings); end >= 0 {
		return s[:end]
	}
	return s
}

// cutAfterPerfective is what comes off when the perfective gerund is not
// there: the reflexive, and then the first of the adjective's, the verb's and
// the noun's endings that fits — one of the three, never two.
func cutAfterPerfective(s string, rv int) string {
	s = cutOne(s, rv, reflexive)
	for _, endings := range [][]string{adjectival, verbal, noun} {
		if end := cutEnding(s, rv, endings); end >= 0 {
			return s[:end]
		}
	}
	return s
}

// trimTail is the stemmer's last step: what is left once the main endings are
// gone — the derivational, the reflexive, the stem's `и` and what a word form
// ends with and its stem does not — and what no table holds (cutTail), cut
// again until nothing more comes off a word longer than its RV region.
func trimTail(s string, rv int) string {
	for cut := true; cut && len(s) > rv; {
		cut = false
		for _, endings := range [][]string{derivational, reflexive, iSuffix, dangling} {
			if end := cutEnding(s, rv, endings); end >= 0 {
				s, cut = s[:end], true
			}
		}
		if end := cutTail(s, rv); end >= 0 {
			s, cut = s[:end], true
		}
	}
	return s
}

// The ending tables, each longest first.
var (
	// derivational: what makes a noun of an adjective — "новость",
	// "специальность" — cut before the endings and after them, so that the
	// nominative and the other cases meet.
	derivational = []string{"ость", "ост"}
	// perfective: the perfective gerund after a consonant, with its
	// reflexive and its `ши`. The bare `в` is not here.
	perfective = []string{"ившись", "ивши", "ывшись", "ывши"}
	// reflexive: the reflexive of a verb.
	reflexive = []string{"ся", "сь"}
	// adjectival: the adjective's ending, a participle's too.
	adjectival = []string{"ого", "его", "ому", "ему", "ими", "ыми", "ие", "ые", "ей", "ий", "ый", "ой", "ем", "им", "ым", "ом", "их", "ых", "ую", "юю", "ая", "яя", "ою", "ею", "ее", "ое"}
	// verbal: the verb's ending.
	verbal = []string{"ейте", "йте", "ишь", "ешь", "ите", "нно", "ет", "ит", "ут", "ют"}
	// noun: the noun's ending.
	noun = []string{"иями", "ями", "ами", "ием", "ией", "иям", "ах", "ях", "ев", "ов", "ие", "ье", "ей", "ой", "ий", "ям", "ам", "ем", "ом", "ию", "ия", "а", "е", "и", "о", "у", "ы", "ю", "я"}
	// iSuffix: the stem's last `и`, once the ending is gone.
	iSuffix = []string{"и"}
	// dangling: what a word form ends with and its stem does not — a soft
	// sign, an imperative's `й`, an infinitive's `ть`, the past's `ил` and
	// `ел` after a consonant.
	dangling = []string{"ейше", "ейш", "ть", "ь", "й", "ил", "ел"}
)

// cutEnding strips the longest of the endings that s ends with, when it
// lies whole after the first vowel — in s[rv:]. It answers the length of
// what remains, or -1 when none fits: the stem keeps its first vowel and
// one letter more.
func cutEnding(s string, rv int, endings []string) int {
	for _, e := range endings {
		if len(s)-len(e) >= rv && strings.HasSuffix(s, e) {
			return len(s) - len(e)
		}
	}
	return -1
}

// cutTail strips what no table of endings holds: the past's `л` (cutPastL)
// and the participle's `н` (cutParticipleN).
func cutTail(s string, rv int) int {
	if end := cutPastL(s, rv); end >= 0 {
		return end
	}
	return cutParticipleN(s, rv)
}

// cutPastL strips the past's `л` after a vowel other than и and е — their
// `ил` and `ел` are cut whole (the dangling table), so that "говорил" and
// "говорит" meet — in a word four letters long at least. It answers the length
// of what remains, or -1.
func cutPastL(s string, rv int) int {
	const past = "аяоыуюэ"
	if len(s)-2 < rv || !strings.HasSuffix(s, "л") || len(s) < 4 {
		return -1
	}
	before, _ := utf8.DecodeLastRuneInString(s[:len(s)-2])
	if !strings.ContainsRune(past, before) {
		return -1
	}
	return len(s) - 2
}

// cutParticipleN strips the participle's `н` — as many as stand there — after
// a vowel, when three letters at least remain: so "сделан", "сделана" and
// "сделанный" keep the stem of "сделать", and "данные" keeps its `нн` rather
// than become the particle "да". It answers the length of what remains, or -1.
func cutParticipleN(s string, rv int) int {
	n := 0
	for len(s) >= 2*(n+1) && s[len(s)-2*(n+1):len(s)-2*n] == "н" {
		n++
	}
	if n == 0 || len(s) < 2*(n+1) || len(s)-2*n < rv || len(s)-2*n < 6 {
		return -1
	}
	// Before the run a vowel, and not `и`: "логин" and "логи" are two words.
	before, _ := utf8.DecodeLastRuneInString(s[:len(s)-2*n])
	if !isRUVowel(before) || before == 'и' {
		return -1
	}
	return len(s) - 2*n
}

// isRUVowel names the vowels of Russian.
func isRUVowel(r rune) bool {
	switch r {
	case 'а', 'е', 'и', 'о', 'у', 'ы', 'э', 'ю', 'я':
		return true
	}
	return false
}

// fillBatch is how many chunks one statement of a fill sets.
const fillBatch = 200

// normWordsIndex is the index of the normalised word search: BM25 over text_norm, under the same configuration as
// the word search's own. It is built when the setting is turned on and by nothing else: the ledger builds no index
// an installation may never read.
const normWordsIndex = "chunks_by_norm_words"

// normRefreshEvery is how long a "no chunk waits" answer stands before a search asks again. A process that runs
// no pass would keep the answer for good: a chunk written meanwhile by a process with the setting off would not be
// found until a restart. Under it, such a chunk is not seen for as long as this and one statement.
const normRefreshEvery = 30 * time.Second

// aChunkWaits is the one statement the store knows a waiting chunk by — no normalised words, or words made by
// another rule than the store's: it stops at the first.
const aChunkWaits = `SELECT EXISTS (SELECT 1 FROM chunks WHERE text_norm IS NULL OR norm_rule <> $1)`

// SetNormalisedWords turns the word search's normalisation (CAPSA_FTS_NORM) on or off. On, a write carries each new
// chunk's text_norm and the word search reads that column; off, the column is left alone and the search reads a
// chunk's text. The index over the column is built here, at the door every process passes and before the first
// request, as the vector index is. The method answers nothing, so a build the server refused is kept and is
// answered by the first search that needs the index. It is called before the first request: the two fields are not
// guarded against a goroutine. Turned on, one statement says whether a chunk of the database waits for its column
// under the store's rule; turned off, none is sent.
func (s *Store) SetNormalisedWords(on bool) {
	s.norm, s.normErr = on, error(nil)
	if on {
		s.normErr = s.ensureNormIndex(context.Background())
		s.refreshNormWaiting(context.Background())
		return
	}
	s.normWaiting.Store(true)
}

// SetNormRule gives the store the rule it makes the normalised words by (NormRule): a write's text_norm, the
// pass's and the query's words come from it, and a chunk made by another rule waits for the pass as one with no
// words does — the word search reads a chunk's text until none waits. It is called before the first request and
// before the normalisation is turned on, whose statement then asks under this rule; a store nobody told is the
// first rule's. Until a statement says none does, a chunk is taken to wait.
func (s *Store) SetNormRule(rule NormRule) {
	s.normRule = rule
	s.normWaiting.Store(true)
}

// normWords is a query's text normalised by the store's rule: the column and the query come from one normaliser.
func (s *Store) normWords(text string) string { return normWordsBy(text, s.normRule) }

// wordsReadText reports whether the word search, the normalisation on, answers from a chunk's text: while a chunk
// waits for its normalised words — and until normRefresh has passed since the last one was said to. The answer is
// refreshed here, where it is read, and never on a write of this process: under the setting a write carries the
// column, and a chunk that waits is another process's, written with the setting off.
func (s *Store) wordsReadText(ctx context.Context) bool {
	if fresh := time.Since(time.Unix(0, s.normChecked.Load())) < s.normRefresh; s.normWaiting.Load() || fresh {
		return s.normWaiting.Load()
	}
	s.refreshNormWaiting(ctx)
	return s.normWaiting.Load()
}

// refreshNormWaiting asks whether a chunk of the database waits for its normalised words under the store's rule and
// keeps the answer. A statement that fails keeps the search on the text — the column that never finds less — and is
// asked again after normRefresh, not at every search.
func (s *Store) refreshNormWaiting(ctx context.Context) {
	s.normChecked.Store(time.Now().UnixNano())
	var waiting bool
	if err := s.db.QueryRowContext(ctx, aChunkWaits, int16(s.normRule)).Scan(&waiting); err != nil {
		waiting = true
	}
	s.normWaiting.Store(waiting)
}

// CountChunksWithoutNorm is how many chunks of the whole database wait for its normalised words under the store's
// rule: those a write left while the normalisation was off, and those made by another rule — the pass has reached
// neither. The store keeps the same answer for its searches.
func (s *Store) CountChunksWithoutNorm(ctx context.Context) (int, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM chunks WHERE text_norm IS NULL OR norm_rule <> $1`, int16(s.normRule)).Scan(&n); err != nil {
		return 0, fmt.Errorf("count the chunks without normalised words: %w", mapErr(err))
	}
	s.normChecked.Store(time.Now().UnixNano())
	s.normWaiting.Store(n > 0)
	return int(n), nil
}

// normColumns is a new chunk's text_norm and the rule it was made by: the heading and the text normalised under the
// rule a write carries; under the zero rule — the normalisation off — the column is empty and the rule is the
// first one's, the column's default: nothing was made.
func normColumns(of NormRule, heading, text string) (norm *string, rule int16) {
	if of == 0 {
		return nil, int16(NormRuleWhole)
	}
	n := normChunkText(heading, text, of)
	return &n, int16(of)
}

// writeRule is what a write of this store makes a chunk's normalised words by: its rule under the normalisation,
// the zero rule — the column empty — with the setting off.
func (s *Store) writeRule() NormRule {
	if !s.norm {
		return 0
	}
	return s.normRule
}

// ensureNormIndex builds the index of the normalised word search where the database has none. A second start
// changes nothing.
func (s *Store) ensureNormIndex(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS `+normWordsIndex+` ON chunks USING bm25 (text_norm) WITH (text_config = 'simple')`)
	if err != nil {
		return fmt.Errorf("the index of the normalised words: %w", mapErr(err))
	}
	return nil
}

// pageOfConcepts is the concepts of one page of a fill: their keys after the cursor, in key order.
const pageOfConcepts = `SELECT c.id, c.key FROM concepts c WHERE c.key > $1 ORDER BY c.key LIMIT $2`

// chunksWithoutNorm is the chunks of a page's concepts that wait for their normalised words under a rule — none, or
// another rule's: their concept, ordinal, heading and text.
const chunksWithoutNorm = `SELECT k.concept_id, k.ord, COALESCE(k.data->>'heading', ''), k.text
	FROM chunks k JOIN concepts c ON c.id = k.concept_id
	WHERE c.id = ANY($1::bigint[]) AND (k.text_norm IS NULL OR k.norm_rule <> $2)
	ORDER BY c.key, k.ord`

// setTextNorm is one statement of a fill: each chunk named takes its normalised heading and text and the rule they
// were made by, only while it has none or another rule's. The count is the chunks it set.
const setTextNorm = `UPDATE chunks k SET text_norm = v.norm, norm_rule = $4
	FROM unnest($1::bigint[], $2::int[], $3::text[]) AS v(concept_id, ord, norm)
	WHERE k.concept_id = v.concept_id AND k.ord = v.ord AND (k.text_norm IS NULL OR k.norm_rule <> $4)`

// FillTextNorm makes the text_norm of the chunks that wait for it under the store's rule, concept by concept: the
// concepts in key order after the key after, up to limit of them in a page, and the chunks under them that wait. No audit
// row: the content is what it was. It answers how many it made, the key of the last concept of the page — the
// cursor of the next call — and whether the page was full. What a page made stands if a later statement fails:
// the cursor stays where the page began, and the chunks done are skipped next time. A page of nothing (limit zero
// or less) is nothing. The options are the interface's: nothing is sent unawaited here, a call that returns has
// committed. The end of a pass — a page that was not full — is where the store asks again whether a chunk waits:
// two processes may each run a pass, and each then answers for what both made.
func (s *Store) FillTextNorm(ctx context.Context, after string, limit int, _ ...store.SendOption) (made int, last string, more bool, err error) {
	if limit <= 0 {
		return 0, after, false, nil
	}
	page, last, err := s.fillPage(ctx, after, limit)
	if err != nil {
		return 0, after, false, err
	}
	if len(page) == 0 {
		s.refreshNormWaiting(ctx)
		return 0, after, false, nil
	}
	rows, err := s.chunksWithoutNorm(ctx, page)
	if err != nil {
		return 0, after, false, err
	}
	for start := 0; start < len(rows); start += fillBatch {
		n, err := s.setTextNorm(ctx, rows[start:min(start+fillBatch, len(rows))])
		made += n
		if err != nil {
			return made, after, false, err
		}
	}
	if more = len(page) == limit; !more {
		s.refreshNormWaiting(ctx)
	}
	return made, last, more, nil
}

// fillPage is the concepts of one page of a fill: their ids in the page's order, and the key of the last.
func (s *Store) fillPage(ctx context.Context, after string, limit int) (ids []int64, last string, err error) {
	rows, err := s.db.QueryContext(ctx, pageOfConcepts, after, limit)
	if err != nil {
		return nil, "", fmt.Errorf("fill normalised words: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id, &last); err != nil {
			return nil, "", fmt.Errorf("fill normalised words: %w", mapErr(err))
		}
		ids = append(ids, id)
	}
	return ids, last, mapErr(rows.Err())
}

// normChunk is a chunk a fill reads: where it is, and the heading and the text it normalises.
type normChunk struct {
	conceptID int64
	ord       int
	heading   string
	text      string
}

// chunksWithoutNorm reads the chunks of the page's concepts that wait for their normalised words, in the order of the
// concepts' keys and the chunks' ordinals.
func (s *Store) chunksWithoutNorm(ctx context.Context, ids []int64) ([]normChunk, error) {
	rows, err := s.db.QueryContext(ctx, chunksWithoutNorm, ids, int16(s.normRule))
	if err != nil {
		return nil, fmt.Errorf("fill normalised words: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []normChunk
	for rows.Next() {
		var c normChunk
		if err := rows.Scan(&c.conceptID, &c.ord, &c.heading, &c.text); err != nil {
			return nil, fmt.Errorf("fill normalised words: %w", mapErr(err))
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

// setTextNorm is one statement of a fill on a batch of chunks. The count is the chunks it set.
func (s *Store) setTextNorm(ctx context.Context, batch []normChunk) (int, error) {
	ids := make([]int64, len(batch))
	ords := make([]int, len(batch))
	norms := make([]string, len(batch))
	for i, c := range batch {
		ids[i], ords[i], norms[i] = c.conceptID, c.ord, normChunkText(c.heading, c.text, s.normRule)
	}
	res, err := s.db.ExecContext(ctx, setTextNorm, ids, ords, norms, int16(s.normRule))
	if err != nil {
		return 0, fmt.Errorf("fill normalised words: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	return int(n), mapErr(err)
}
