package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The word search's opt-in normalisation (CAPSA_FTS_NORM=1). The engine's
// index tokenises without stemming and names no language, so a Russian
// question in another case than the document finds it by the luck of an
// exact form, and an identifier written in camelCase (memoryChanges) only
// as a whole. With the setting on, a write stores a chunk's normalised
// heading and text as a second property, text_norm, under a BM25 index of
// its own, and the word search asks of that property, the query made by the
// same normaliser: a Russian word as its stem, an identifier as its whole
// form and as its words. Nothing here calls a model, and with the setting off nothing of this is
// on any path: the search reads `text` as it did.

// PropTextNorm is a chunk's normalised property: its heading and its text,
// word by word, as normWords makes them. Its index is helixdb.IdxChunkTextNorm.
const PropTextNorm = "text_norm"

// normChunkText is the `text_norm` of a chunk: its heading and its text,
// normalised. The heading is in it, although the word search never matched
// it: the index of the normalised property is this property's own.
func normChunkText(heading, text string) string {
	return normWords(heading + "\n" + text)
}

// normWords normalises a text as the index tokenises it: a term is a run of
// letters or digits and everything else separates terms. An identifier
// written in camelCase is cut where its words meet (cutIdentifier): its
// whole form in lower case is kept, then its parts, lower-cased and left as
// they are — an identifier is not stemmed. Any other term is lower-cased and its `ё` made
// `е`; one of Cyrillic letters only is reduced to its stem (stemRU); any
// other is left as it is — a Latin word is the engine's to split, so it is
// found as with the setting off. The terms are joined by one space, which is
// all the tokeniser needs.
func normWords(text string) string {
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
		if parts := cutIdentifier(text[:end]); parts != nil {
			// The whole form beside the parts: a spelling of the identifier
			// in lower case alone is not cut, and it must find the chunk as
			// it did with the setting off.
			writeTerm(&b, strings.ToLower(text[:end]))
			for _, part := range parts {
				writeTerm(&b, strings.ToLower(part))
			}
		} else {
			writeTerm(&b, normTerm(text[:end]))
		}
		text = text[end:]
	}
	return b.String()
}

// writeTerm appends a normalised term to the text, one space between terms.
func writeTerm(b *strings.Builder, term string) {
	if b.Len() > 0 {
		b.WriteByte(' ')
	}
	b.WriteString(term)
}

// isTermRune reports whether a rune continues a term, as in the engine's
// index: a letter or a digit.
func isTermRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// cutIdentifier cuts a term where an identifier is written in camelCase and
// answers its parts in the term's own case, or nil when the term is not cut:
// before an upper-case letter that follows a lower-case letter or a digit
// (memoryChanges → memory, changes; bge3Small → bge3, small), and before
// the word that ends a run of two capitals at least (HTTPServer → http,
// server; IPv4 is not cut — one capital is no run). A capital that a digit
// follows ends no run (UTF8String → utf8, string), and a term with no
// upper-case letter but its first is not an identifier (BM25, backend,
// Russian): it is one term.
func cutIdentifier(term string) []string {
	var cuts []int
	for at := 0; at < len(term); {
		r, size := utf8.DecodeRuneInString(term[at:])
		if at > 0 && unicode.IsUpper(r) {
			before, bs := utf8.DecodeLastRuneInString(term[:at])
			first, _ := utf8.DecodeLastRuneInString(term[:at-bs])
			after, _ := utf8.DecodeRuneInString(term[at+size:])
			switch {
			case unicode.IsLower(before) || unicode.IsDigit(before),
				unicode.IsUpper(first) && unicode.IsUpper(before) && unicode.IsLower(after):
				cuts = append(cuts, at)
			}
		}
		at += size
	}
	if cuts == nil {
		return nil
	}
	parts := make([]string, 0, len(cuts)+1)
	start := 0
	for _, c := range cuts {
		parts = append(parts, term[start:c])
		start = c
	}
	return append(parts, term[start:])
}

// normTerm normalises one term that is not an identifier cut by
// cutIdentifier.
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
// the stem its inflections share. An ending is cut only after the first
// vowel (the RV region, as the published Snowball Russian stemmer names it,
// whose order of steps this follows with tables of its own): the
// derivational `ость` and `ост`, the perfective gerund, or the reflexive and
// then the adjective's, the verb's or the noun's ending; then, until
// nothing more comes off, the same derivational, the stem's `и`, and what a
// word form ends with and its stem does not — a soft sign, an imperative's
// `й`, an infinitive's `ть`, the past's `л` after a vowel and its `ил`/`ел`
// after a consonant, the participle's `н` after a vowel. A word with no
// vowel, or with nothing after its first one, is left as it is.
//
// A stem is not a lemma: forms of one word may keep two stems (a fleeting
// vowel: "решает" and "решил"), and two words may share one; the word
// search weighs what it finds. Unlike the Snowball stemmer, "делал" and
// "делает" meet, "журнал" and "журнала" keep one stem, "сделан" and
// "сделала" too, and the bare perfective `в` is not cut — it took the
// `-ов` of a genitive plural for a gerund.
func stemRU(w string) string {
	rv := -1
	for i, r := range w {
		if isRUVowel(r) {
			rv = i + utf8.RuneLen(r)
			break
		}
	}
	if rv < 0 || rv >= len(w) {
		return w
	}
	s := w
	if end := cutEnding(s, rv, derivational); end >= 0 {
		s = s[:end]
	}
	if end := cutEnding(s, rv, perfective); end >= 0 {
		s = s[:end]
	} else {
		if end := cutEnding(s, rv, reflexive); end >= 0 {
			s = s[:end]
		}
		if end := cutEnding(s, rv, adjectival); end >= 0 {
			s = s[:end]
		} else if end := cutEnding(s, rv, verbal); end >= 0 {
			s = s[:end]
		} else if end := cutEnding(s, rv, noun); end >= 0 {
			s = s[:end]
		}
	}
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

// cutTail strips what no table of endings holds: the past's `л` after a
// vowel other than и and е (their `ил` and `ел` are cut whole, so that
// "говорил" and "говорит" meet), and the participle's `н` — as many as
// stand there — after a vowel, when three letters at least remain: so
// "сделан", "сделана" and "сделанный" keep the stem of "сделать", and
// "данные" keeps its `нн` rather than become the particle "да".
func cutTail(s string, rv int) int {
	const past = "аяоыуюэ"
	if len(s)-2 >= rv && strings.HasSuffix(s, "л") && len(s) >= 4 {
		if before, _ := utf8.DecodeLastRuneInString(s[:len(s)-2]); strings.ContainsRune(past, before) {
			return len(s) - 2
		}
	}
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

// fillBatch is how many chunks one request of a fill sets — two steps a
// chunk, well under the planner's budget (doc.go, "The size of one request").
const fillBatch = 200

// FillTextNorm makes the `text_norm` of the chunks that have none — written
// before the normalisation was turned on — concept by concept: the concepts
// in key order after the key, up to limit of them in a page, and the chunks
// under them that lack the property. One page: a read of the concepts and
// of those chunks' heading and text, then one write per fillBatch of them
// that sets each its normalised property; nothing else of a chunk changes
// and no audit row is written (the content is what it was, as in the
// indexer's pass). It answers how many it made, the key of the last concept
// of the page — the cursor of the next call — and whether the page was
// full: more concepts may stand after it. The walk is over the concepts on
// their `key` range: no page of it ranges over the chunk nodes' `$id`,
// which no index orders. A page's writes are awaited like any request
// unless Unawaited is given: a pass over many pages sends every page but its
// last that way. A page of nothing (limit zero) is nothing.
func (r *Repo) FillTextNorm(ctx context.Context, after string, limit int, opts ...SendOption) (made int, last string, more bool, err error) {
	if limit <= 0 {
		return 0, after, false, nil
	}
	cs, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).After("key", after).Asc("key").Limit(limit).Props("$id", "key"))
	if err != nil {
		return 0, after, false, opErr("fill normalised words", err)
	}
	if err := rowErr(cs); err != nil {
		return 0, after, false, fmt.Errorf("fill normalised words: %w", err)
	}
	if len(cs) == 0 {
		// Nothing is left: an empty request is not one to the engine — its
		// planner refuses a batch with no entry in it.
		return 0, after, false, nil
	}
	ids := make([]int64, len(cs))
	for i := range cs {
		ids[i] = cs[i].ID()
	}
	q := helix.ReadQuery("chunks_without_text_norm")
	cn := q.ParamArray("ids", ids, helix.ParamTypeI64())
	q.VarAs("k", helix.G().N(helix.NodeParam(cn.Name)).Out(helixdb.EdgeHasChunk).
		Where(helix.PredNot(helix.PredHasKey(PropTextNorm))).ValueMap("$id", "heading", "text"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("k"), &out); err != nil {
		return 0, after, false, opErr("fill normalised words", err)
	}
	rows, err := Rows(out["k"])
	if err != nil {
		return 0, after, false, fmt.Errorf("fill normalised words: %w", err)
	}
	if err := rowErr(rows); err != nil {
		return 0, after, false, fmt.Errorf("fill normalised words: %w", err)
	}
	// What a page made stands if a later batch fails: the cursor stays where
	// the page began, and the chunks done are skipped next time.
	for start := 0; start < len(rows); start += fillBatch {
		n, err := r.setTextNorm(ctx, rows[start:min(start+fillBatch, len(rows))], opts...)
		made += n
		if err != nil {
			return made, after, false, opErr("fill normalised words", err)
		}
	}
	return made, cs[len(cs)-1].Str("key"), len(cs) == limit, nil
}

// setTextNorm is one request of a fill: the chunks by their ids, each its
// normalised heading and text. The count is the chunks the request set.
func (r *Repo) setTextNorm(ctx context.Context, rows []Row, opts ...SendOption) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	w := newWrite("fill_chunk_text_norm")
	for i := range rows {
		n := strconv.Itoa(i)
		w.Bind("k"+n, ByID(w.I64s("ids"+n, []int64{rows[i].ID()})))
		w.Set("s"+n, "k"+n, "k"+n, helix.Props{helix.Prop(PropTextNorm, w.Str(PropTextNorm+n, normChunkText(rows[i].Str("heading"), rows[i].Str("text"))))})
	}
	ans, err := r.Send(ctx, w, opts...)
	if err != nil {
		return 0, err
	}
	made := 0
	for i := range rows {
		if ans.Has("s" + strconv.Itoa(i)) {
			made++
		}
	}
	return made, nil
}

// rowErr is the first decode error of a page of rows, or nil.
func rowErr(rows []Row) error {
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return err
		}
	}
	return nil
}
