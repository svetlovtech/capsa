package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// The word search's normalisation (CAPSA_FTS_NORM, on by default). The word search's plain index, over a chunk's
// text as written, is without stemming and names no language, so a Russian question in another case than the
// document finds it by the luck of an exact form.
// With the setting on, a chunk's normalised heading and text stand in text_norm — and its concept's title in those of
// the first chunk alone —, under a BM25 index of its own, and
// the word search asks of that column, the query made by the same normaliser — once no chunk of the database
// waits for its column. A chunk written while the setting was off is found through its text until the pass has
// reached it, so no search finds less than it did before the setting came on; one made by the rule before an
// upgrade that changed the rule is read through its text until then too, and in that window the forms a stemmer
// joins are not found there. Nothing here calls a model, and with the setting off nothing of this is on any path.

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
// another rule than the store's: it stops at the first. It asks of the live concepts alone, as the fill does: a
// chunk of the trash is nobody's to make, and is counted again when its concept is brought back. The search counts
// a chunk of a newer rule as waiting too, and reads the text as written while one stands: an older binary never
// ranks a newer rule's words with its own normaliser — the pass alone leaves them alone (chunksWithoutNormSQL).
const aChunkWaits = `SELECT EXISTS (SELECT 1 FROM chunks k JOIN concepts c ON c.id = k.concept_id AND c.deleted_at IS NULL
	WHERE k.text_norm IS NULL OR k.norm_rule <> $1)`

// pageOfConcepts is the concepts of one page of a fill: their keys after the cursor, in key order.
const pageOfConcepts = `SELECT c.id, c.key FROM concepts c WHERE c.key > $1 ORDER BY c.key LIMIT $2`

// chunksWithoutNormSQL is the chunks of a page's concepts that the pass makes again — no normalised words, or words
// made by an OLDER rule than the store's: their concept, ordinal, the concept's title, the heading and the text. A
// chunk made by a newer rule is left as it is: were it taken, a server on the rule before would make again what a
// newer binary wrote, and the two passes would undo each other for as long as both ran, each over the whole base.
// The comparison holds while a new rule stands above the last, as each one has.
const chunksWithoutNormSQL = `SELECT k.concept_id, k.ord, COALESCE(c.data->>'title', ''), COALESCE(k.data->>'heading', ''), k.text
	FROM chunks k JOIN concepts c ON c.id = k.concept_id
	WHERE c.id = ANY($1::bigint[]) AND c.deleted_at IS NULL AND (k.text_norm IS NULL OR k.norm_rule < $2)
	ORDER BY c.key, k.ord`

// setTextNormSQL is one statement of a fill, the second of its transaction (holdConceptsSQL is the first): each chunk
// named takes its normalised words and the rule they were made by, only while it has none or an older rule's — a chunk
// of a newer rule's is left as it is (chunksWithoutNormSQL) — and only
// while the row still holds the heading and the text the pass read, sent back beside the words, and its concept the title
// the pass read: a chunk a write put another text at, or a concept another title, between the read and this statement, is
// left as that write did — waiting — and the next pass reads it again. The concept's row is held FOR SHARE first: a
// statement's snapshot is its own, and a row re-read after a wait is re-checked alone, so without that hold the title
// compared would be the snapshot's. The count is the chunks it set.
const setTextNormSQL = `UPDATE chunks k SET text_norm = v.norm, norm_rule = $6
	FROM concepts c, unnest($1::bigint[], $2::int[], $3::text[], $4::text[], $5::text[], $7::text[]) AS v(concept_id, ord, norm, heading, text, title)
	WHERE c.id = k.concept_id AND COALESCE(c.data->>'title', '') = v.title AND k.concept_id = v.concept_id AND k.ord = v.ord
		AND COALESCE(k.data->>'heading', '') = v.heading AND k.text = v.text AND (k.text_norm IS NULL OR k.norm_rule < $6)`

// holdConceptsSQL is the first statement of a fill's transaction: the rows of the batch's concepts, each once, in id
// order, held FOR SHARE to the commit — the writer's order, a concept's row before its chunks (changeConcept). A write
// that changed a title and holds its concept makes the fill wait, and the statement that follows takes its snapshot
// after that commit; a write that comes after waits for the fill, and by its setting clears the words or makes the new
// ones itself.
const holdConceptsSQL = `SELECT id FROM concepts WHERE id = ANY($1::bigint[]) ORDER BY id FOR SHARE`

// firstChunkOrd is the ordinal of a concept's first chunk: the chunker numbers a body's sections from 0.
const firstChunkOrd = 0

// normChunkText is the text_norm of a chunk: its heading and its text, normalised by a rule — and, for the first chunk
// alone, the concept's title before them, as the frontmatter holds it: folded and cut by the normaliser as every word
// is, and never beyond the first chunk, where the index would count a term it has already. The write (writeChunks) and
// the pass (setTextNorm) make a chunk's words here and nowhere else, so the two give one text_norm. The heading is in
// it, although the index over text never held it: the index over text_norm is this column's own.
func normChunkText(title, heading, text string, ord int, rule normRule) string {
	if ord == firstChunkOrd {
		return normWordsBy(title+"\n"+heading+"\n"+text, rule)
	}
	return normWordsBy(heading+"\n"+text, rule)
}

// isTermRune reports whether a rune continues a term: a letter or a digit — and a combining mark of the Arabic
// block: the vowel signs of the script are of no letter class, and a vocalised word would be cut at its first one.
// A combining mark of any other script still ends a term, as before.
func isTermRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r >= 0x0600 && r <= 0x06FF && unicode.Is(unicode.Mn, r)
}

// isHan reports whether a rune is of the Han script — the letters of the script, as isTermRune keeps a term to it.
// The cut of normRuleHanPairs reads it alone.
func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }

// NormRule is the rule the normalised words are made by. A chunk's text_norm is made by one, the column
// norm_rule says which, and the store asks it before its word search reads that column: a base made by an older
// rule is made again by the pass, one made by a newer rule is left as it is, and until the pass has reached it the
// search reads a chunk's text. The zero value is no rule: a write carries no normalised words at all.
type normRule int16

const (
	// NormRuleWhole leaves an identifier whole: a term is a run of letters or digits, and the word search's
	// own tokeniser splits a Latin identifier as it does a chunk's text. It is the rule of every base made before
	// the rule was recorded.
	normRuleWhole normRule = 1 + iota
	// NormRuleCase cuts an identifier at its case boundaries: memoryList, HTTPServer, 404Error.
	normRuleCase
	// NormRuleDigit is normRuleCase, and a digit beside a letter is a boundary too: bge3, E4021.
	normRuleDigit
	// NormRuleStem is normRuleDigit, and an English word is reduced to its stem by stemEN, as a Russian one is by
	// stemRU. It is the store's rule: every normalised word is made by it, and a base made by another rule is made
	// again by the pass.
	normRuleStem
	// NormRuleStemLang is normRuleStem, and a French or a Spanish word is reduced to its stem by its own stemmer,
	// stemFR or stemES, after its accents are folded (foldAccent); a word is sent to one by the letters of the term
	// as written (langOf). It is the store's rule: a base made under the rule before it was made without the two
	// stemmers, and is made again by the pass.
	normRuleStemLang
	// NormRuleStemArabic is normRuleStemLang, and an Arabic word is reduced to its stem by stemAR — the article, the
	// endings of the sound plurals and the variants of alef go — as the term's letters say it is Arabic (langOf);
	// a vocalised word and the same word without its harakat give one stem. It is the store's rule: a base made
	// under the rule before it was made without the stemmer, and is made again by the pass.
	normRuleStemArabic
	// NormRuleHanPairs is normRuleStemArabic, and a run of Han characters is cut into its overlapping pairs before
	// the index — 公共图书馆 is 公共 共图 图书 书馆 — on both sides of a search alike: a query's 图书馆 is 图书 书馆,
	// which the document's run holds. A run of one character stands as itself, and a run beside another script's
	// letter or a digit is cut from it. It is the store's rule: a base made under the rule before it was made
	// without the cut, and is made again by the pass.
	normRuleHanPairs
	// NormRuleArArticle is normRuleHanPairs, and stemAR takes the article of an Arabic word off before the
	// definition runs — الحيوان is stemmed as حيوان, by construction. It is the store's rule: a base made under the
	// rule before it was made with the article's letters counted in every length of the definition, and is made
	// again by the pass.
	normRuleArArticle
	// NormRuleFirstTitle is normRuleArArticle, and a concept's title — the frontmatter's — is among the words of its
	// first chunk alone, the one of the least ordinal: a title that stands in the frontmatter alone is in no
	// chunk's text, and was found by no word search. It is the store's rule: a base made under the rule before it
	// was made without the title, and is made again by the pass.
	normRuleFirstTitle
)

// normWordsBy normalises a text by a rule: a term is a run of letters or digits and everything else separates
// terms — cut where the rule says a term is two (termEnd), and from normRuleHanPairs on a run of Han characters
// into its overlapping pairs — and each term is normalised by normTerm. The terms are joined by one space, which is
// all that tokeniser needs. Nothing is allocated but the result.
func normWordsBy(text string, rule normRule) string { return normWordsWith(text, rule, normTerm) }

// normWordsQuery normalises the text of a query: as the index's words are, save that a term of ASCII letters alone
// is asked with its French and its Spanish stem beside its own (normQueryTerm).
func normWordsQuery(text string, rule normRule) string {
	return normWordsWith(text, rule, normQueryTerm)
}

func normWordsWith(text string, rule normRule, term func(string, normRule) string) string {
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
			b.WriteString(term(run[start:next], rule))
			start += termStep(run[start:next], run[next:], rule)
		}
		text = text[end:]
	}
	return b.String()
}

// termStep is how far a run is read past its first term, rest being what the run holds after it: the term's own
// length — and, under normRuleHanPairs, one character past a pair of Han characters that the run continues after
// in the script, where the next pair begins. The pairs overlap; no other term does. A pair that ends the run of
// Han characters is read whole: the one character that would be left is in it — 公共图书馆 is four pairs.
func termStep(first, rest string, rule normRule) int {
	if rule >= normRuleHanPairs && rest != "" {
		r, w := utf8.DecodeRuneInString(first)
		r2, w2 := utf8.DecodeRuneInString(first[w:])
		if isHan(r) && isHan(r2) && w+w2 == len(first) {
			if r3, _ := utf8.DecodeRuneInString(rest); isHan(r3) {
				return w
			}
		}
	}
	return len(first)
}

// termEnd is the length of the first term of a run of term runes: the whole run when the rule cuts nothing in
// it. A cut is before an upper-case letter that follows a lower-case letter or a digit, before the last
// capital of a run of capitals that two lower-case letters follow at least — a run of capitals stays one term,
// at the end of a word and before the one letter of a plural (APIs) — and, from normRuleDigit on, where a
// digit and a letter meet. The first letter is never cut. From normRuleHanPairs on, a term that begins with a
// Han character is a pair of two — the run's cut — or the one character that ends the run.
func termEnd(part string, rule normRule) int {
	if rule == normRuleWhole {
		return len(part)
	}
	if rule >= normRuleHanPairs {
		if r, w := utf8.DecodeRuneInString(part); isHan(r) {
			r2, w2 := utf8.DecodeRuneInString(part[w:])
			if !isHan(r2) {
				return w // 人 stands as itself
			}
			return w + w2 // 公共 of 公共图书馆
		}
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
func isCut(rule normRule, before, prev, r, next, next2 rune) bool {
	switch {
	case unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
		return true // memoryList, 404Error
	case unicode.IsUpper(r) && unicode.IsUpper(prev) && before != 0 && unicode.IsLower(next) && unicode.IsLower(next2):
		return true // HTTPServer, JSONParser: the last capital of a run begins a word
	case rule >= normRuleDigit && unicode.IsDigit(r) != unicode.IsDigit(prev):
		return true // bge3, E4021
	case rule >= normRuleHanPairs && isHan(r) != isHan(prev):
		return true // AI公共图书馆, 3公共: the run of Han characters is cut by its own rule
	}
	return false
}

// normTerm normalises one term under the rule the words are made by — the index's side. From normRuleStem on an
// English word goes through stemEN: the bases made under the rules before it were made without it, and are made
// again. From normRuleStemLang on a word goes to a stemmer by the letters of the term as written (langOf), its
// accents folded before the stemmer (foldAccent) — one rule with the query's side (normQueryTerm), so that a word
// meets its own forms. From normRuleStemArabic on an Arabic word goes through stemAR, its letters as written: no
// accent is folded on the way, which is not the Arabic letters' to touch. An all-Cyrillic word goes through stemRU
// under every rule.
func normTerm(term string, rule normRule) string {
	t := strings.ToLower(term)
	if rule >= normRuleStem {
		switch langOf(t) {
		case wordNone:
		case wordAR:
			if rule >= normRuleStemArabic {
				return stemAR(t)
			}
		case wordEN:
			return stemEN(t)
		case wordFR:
			if rule >= normRuleStemLang {
				return stemFR(foldAccent(t))
			}
		case wordES:
			if rule >= normRuleStemLang {
				return stemES(foldAccent(t))
			}
		}
	}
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

// normWords is a query's text normalised by the store's rule for the word search: the column and the query come
// from one normaliser, and a term gains its other stems beside its own (normQueryTerm).
func (s *Store) normWords(text string) string { return normWordsQuery(text, s.normRule) }

// normWordsOfTerm is a query's text normalised by the term's own form alone — as the column's words are, the other
// side of a search alike. The nearest words measure the query as one string against text_norm, where the stems a
// term gains beside its own are not alternatives but a longer string: scored the lower for them, a word one
// letter off would be lost. The word search keeps normWords.
func (s *Store) normWordsOfTerm(text string) string {
	return normWordsWith(text, s.normRule, normTerm)
}

// wordsReadText reports whether the word search, the normalisation on, answers from a chunk's text: while a chunk
// waits for its normalised words — and until normRefresh has passed since the last one was said to. The answer is
// refreshed here, where it is read, and never on a write of this process: under the setting a write carries the
// column, and a chunk that waits is another process's, written with the setting off.
func (s *Store) wordsReadText(ctx context.Context) bool {
	waiting := s.normWaiting.Load()
	if fresh := time.Since(time.Unix(0, s.normChecked.Load())) < s.normRefresh; waiting || fresh {
		return waiting
	}
	s.refreshNormWaiting(ctx)
	return s.normWaiting.Load()
}

// refreshNormWaiting asks whether a chunk of the database waits for its normalised words under the store's rule and
// keeps the answer. A statement that fails keeps the search on the text — which finds what was written, as before the
// normalisation — and is asked again after normRefresh, not at every search.
func (s *Store) refreshNormWaiting(ctx context.Context) {
	s.normChecked.Store(time.Now().UnixNano())
	var waiting bool
	if err := s.db.QueryRowContext(ctx, aChunkWaits, int16(s.normRule)).Scan(&waiting); err != nil {
		waiting = true
	}
	s.normWaiting.Store(waiting)
}

// broughtBack follows the commit that makes a concept in the trash live again — the restore, and a write of what
// the concept holds. Its chunks count again among those that wait for their normalised words, and the answer the
// word search kept, that none does, would stand for normRefresh: the next search asks again, and reads the text
// while the pass has not made their words. A store keeps the answer for its searches under the setting alone.
func (s *Store) broughtBack() {
	if s.norm {
		s.normChecked.Store(0)
	}
}

// CountChunksWithoutNorm is how many chunks of the whole database wait for its normalised words under the store's
// rule: those a write left while the normalisation was off, and those made by another rule — the older ones the pass
// has not reached, and the newer ones it leaves. It is the search's count (aChunkWaits), not the pass's: a chunk of a
// newer rule is counted here and read through its text, and is never made again. The live concepts' alone, as the fill
// reads them: a concept in the trash is not counted, and is again when it is brought back. The store keeps the same
// answer for its searches.
func (s *Store) CountChunksWithoutNorm(ctx context.Context) (int, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM chunks k JOIN concepts c ON c.id = k.concept_id AND c.deleted_at IS NULL
		WHERE k.text_norm IS NULL OR k.norm_rule <> $1`, int16(s.normRule)).Scan(&n); err != nil {
		return 0, fmt.Errorf("count the chunks without normalised words: %w", mapErr(err))
	}
	s.normChecked.Store(time.Now().UnixNano())
	s.normWaiting.Store(n > 0)
	return int(n), nil
}

// normColumns is a new chunk's text_norm and the rule it was made by: the title, the heading and the text normalised
// under the rule a write carries (normChunkText); under the zero rule — the normalisation off — the column is empty
// and the rule is the first one's, the column's default: nothing was made.
func normColumns(of normRule, title, heading, text string, ord int) (norm *string, rule int16) {
	if of == 0 {
		return nil, int16(normRuleWhole)
	}
	n := normChunkText(title, heading, text, ord, of)
	return &n, int16(of)
}

// writeRule is what a write of this store makes a chunk's normalised words by: its rule under the normalisation,
// the zero rule — the column empty — with the setting off.
func (s *Store) writeRule() normRule {
	if !s.norm {
		return 0
	}
	return s.normRule
}

// ensureNormIndex builds the index of the normalised word search where the database has none, at the store's pair of
// BM25's parameters — an index at another pair is built again first, where the options named one (fts_params.go).
// The read and the statements run under the lock of the builds: two processes that turn the setting on over one
// database at once build the index once, and the one beside a build waits for it and reads it built. A second start
// changes nothing.
func (s *Store) ensureNormIndex(ctx context.Context) error {
	return s.bringWordIndex(ctx, normWordsIndex, "the index of the normalised words",
		s.wordIndexDefinition(`CREATE INDEX IF NOT EXISTS `+normWordsIndex, `text_norm`), true)
}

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

// normChunk is a chunk a fill reads: where it is, and its concept's title, the heading and the text it normalises —
// and sends back, as the proof that the row it writes on is the one it read.
type normChunk struct {
	conceptID int64
	ord       int
	title     string
	heading   string
	text      string
}

// chunksWithoutNorm reads the chunks of the page's concepts that wait for their normalised words, in the order of the
// concepts' keys and the chunks' ordinals.
func (s *Store) chunksWithoutNorm(ctx context.Context, ids []int64) ([]normChunk, error) {
	rows, err := s.db.QueryContext(ctx, chunksWithoutNormSQL, ids, int16(s.normRule))
	if err != nil {
		return nil, fmt.Errorf("fill normalised words: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []normChunk
	for rows.Next() {
		var c normChunk
		if err := rows.Scan(&c.conceptID, &c.ord, &c.title, &c.heading, &c.text); err != nil {
			return nil, fmt.Errorf("fill normalised words: %w", mapErr(err))
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

// setTextNorm is one transaction of a fill on a batch of chunks: the rows of the batch's concepts are held FOR SHARE
// first (holdConceptsSQL), then each chunk takes the words of the title, the heading and the text read, and only a
// row that still holds them (setTextNormSQL). The count is the chunks it set — a chunk rewritten meanwhile, or whose
// concept took another title, is not in it.
func (s *Store) setTextNorm(ctx context.Context, batch []normChunk) (int, error) {
	return s.setChunkWords(ctx, batch, setTextNormSQL, "normalised words", func(c normChunk) string {
		return normChunkText(c.title, c.heading, c.text, c.ord, s.normRule)
	})
}

// setChunkWords is one transaction of a fill on a batch of chunks — the normalised words' (setTextNorm) and the
// dual words' (fts_dual_index.go): the rows of the batch's concepts are held FOR SHARE first (holdConceptsSQL), then
// each chunk takes the words the rule makes of what the fill read, under the statement given, and only a row that
// still holds the heading and the text the pass read, and its concept the title. The count is the chunks it set.
func (s *Store) setChunkWords(ctx context.Context, batch []normChunk, statement, op string, rule func(normChunk) string) (int, error) {
	ids := make([]int64, len(batch))
	ords := make([]int, len(batch))
	norms := make([]string, len(batch))
	headings := make([]string, len(batch))
	texts := make([]string, len(batch))
	titles := make([]string, len(batch))
	held, seen := make([]int64, 0, len(batch)), make(map[int64]bool, len(batch))
	for i, c := range batch {
		ids[i], ords[i], norms[i] = c.conceptID, c.ord, rule(c)
		headings[i], texts[i], titles[i] = c.heading, c.text, c.title
		if !seen[c.conceptID] {
			seen[c.conceptID] = true
			held = append(held, c.conceptID)
		}
	}
	var set int64
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := holdConcepts(ctx, tx, held); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, statement, ids, ords, norms, headings, texts, int16(s.normRule), titles)
		if err != nil {
			return mapErr(err)
		}
		set, err = res.RowsAffected()
		return mapErr(err)
	})
	if err != nil {
		return 0, fmt.Errorf("fill %s: %w", op, err)
	}
	return int(set), nil
}

// holdConcepts is the first statement of a fill's transaction: the rows of the concepts are taken FOR SHARE, each once
// and in id order, and read to the statement's end — the share stands to the transaction's end, past the rows.
func holdConcepts(ctx context.Context, tx *sql.Tx, ids []int64) error {
	rows, err := tx.QueryContext(ctx, holdConceptsSQL, ids)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
	}
	return mapErr(rows.Err())
}
