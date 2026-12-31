package postgres

import (
	"strings"
	"unicode"
)

// The dual terms of a word: the experimental index of the `dual-token` arm (`capsa eval run --arm`, internal/eval).
// To-day's normaliser makes one term of a word, its stem (normTerm); the dual rule makes two — that stem and the
// surface form, the stemmer's own input unstemmed — so that a chunk is found by the one the query uses and ranked
// by both: a stem that joins two words (university and universal) is told apart by their surfaces, and a surface the
// stemmer changed (running) is still met by its own form. The two are joined by a space, which is all the tokeniser
// needs, and a word whose stem is its surface stands once. Nothing here is read by the default search.

// dualSurface is a word's surface form under the rule its stem is made by: the stemmer's input, unstemmed — lower
// case; a French or a Spanish word with its accents folded, as stemFR and stemES read it; a Cyrillic word with its
// ё → е, as stemRU reads it; an Arabic word as written, no accent being the Arabic letters' to fold.
func dualSurface(term string, rule normRule) string {
	t := strings.ToLower(term)
	if rule >= normRuleStemLang {
		switch langOf(t) {
		case wordFR, wordES:
			return foldAccent(t)
		case wordNone, wordEN, wordAR:
		}
	}
	if isCyrillic(t) {
		return strings.ReplaceAll(t, "ё", "е")
	}
	return t
}

// isCyrillic says whether every letter of a term is Cyrillic, as normTerm reads a word stemRU's.
func isCyrillic(t string) bool {
	for _, r := range t {
		if !unicode.Is(unicode.Cyrillic, r) {
			return false
		}
	}
	return true
}

// dualTerm is the index's two terms of a word under the dual rule: the stem normTerm makes and the surface
// dualSurface makes, the stem first; one term when the two are the same word.
func dualTerm(term string, rule normRule) string {
	stem, surface := normTerm(term, rule), dualSurface(term, rule)
	if surface == stem {
		return stem
	}
	return stem + " " + surface
}

// dualQueryTerm is the query's two terms under the dual rule: the stems the query asks a word by (normQueryTerm —
// its own, and for a word of ASCII letters its French and its Spanish stems beside it) and its surface, once.
func dualQueryTerm(term string, rule normRule) string {
	stems, surface := normQueryTerm(term, rule), dualSurface(term, rule)
	for s := range strings.FieldsSeq(stems) {
		if s == surface {
			return stems
		}
	}
	return stems + " " + surface
}

// normWordsDual normalises a text as the dual index's words, the index's side.
func normWordsDual(text string, rule normRule) string { return normWordsWith(text, rule, dualTerm) }

// normWordsDualQuery normalises a query's text as the dual index's words, the query's side.
func normWordsDualQuery(text string, rule normRule) string {
	return normWordsWith(text, rule, dualQueryTerm)
}
