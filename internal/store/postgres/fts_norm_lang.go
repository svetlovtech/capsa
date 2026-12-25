package postgres

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A word is sent to a stemmer by the letters of the term as written (langOf), under one rule on the index's side
// and on the query's, so that a word meets its own forms. A term of ASCII letters alone is an English word's, as
// before: its stem on the index's side changes nowhere. A letter of French alone sends to the French stemmer, a
// letter of Spanish alone to the Spanish one. é alone, and ü alone, are both languages': they go to the French
// stemmer — under either the word meets its own forms, both folding the letter to its base before the stemmer. A
// term whose every letter is Arabic — a haraka of the block and the tatweel count with them, the stemmer drops
// them — goes to the Arabic stemmer, its letters left as written: no accent of the Latin letters is folded there. A
// term with a digit, or with a letter of neither list, or Arabic beside Latin, is left as it is.
type wordLang int

const (
	wordNone wordLang = iota
	wordEN
	wordFR
	wordES
	wordAR
)

const (
	lettersFR   = "èêëàâîïôûùçœ"
	lettersES   = "áíóúñ"
	lettersBoth = "éü"
)

// isArabicRune reports whether r is of the Arabic block as the stemmer reads a word: a letter of the script, a
// combining mark of the block (the harakat are of no script and of no letter class) or the tatweel.
func isArabicRune(r rune) bool {
	return unicode.Is(unicode.Arabic, r) || r >= 0x0600 && r <= 0x06FF && (unicode.Is(unicode.Mn, r) || r == 0x0640)
}

// langOf says which stemmer a lowercased term is for.
func langOf(t string) wordLang {
	if t == "" {
		return wordNone
	}
	fr, es, both, ar := false, false, false, false
	for _, r := range t {
		switch {
		case r >= 'a' && r <= 'z':
		case strings.ContainsRune(lettersFR, r):
			fr = true
		case strings.ContainsRune(lettersES, r):
			es = true
		case strings.ContainsRune(lettersBoth, r):
			both = true
		case isArabicRune(r):
			ar = true
		default:
			return wordNone
		}
	}
	switch {
	case fr:
		return wordFR
	case es:
		return wordES
	case both:
		return wordFR
	case ar:
		// beside a Latin letter the term is of neither language: it was a–z that kept the other flags quiet
		for _, r := range t {
			if r >= 'a' && r <= 'z' {
				return wordNone
			}
		}
		return wordAR
	}
	return wordEN
}

// foldAccent folds the accented letters of the two languages to their base by a table of the normaliser's own — not
// Unicode's general folding: é è ê ë → e; à â á → a; î ï í → i; ô ó → o; û ù ú ü → u; ç → c; ñ → n; œ → oe. The
// word is lowercased by the caller. Nothing is allocated for a word with no letter of the table.
func foldAccent(t string) string {
	var b strings.Builder
	written := 0
	for i, r := range t {
		var to string
		switch r {
		case 'é', 'è', 'ê', 'ë':
			to = "e"
		case 'à', 'â', 'á':
			to = "a"
		case 'î', 'ï', 'í':
			to = "i"
		case 'ô', 'ó':
			to = "o"
		case 'û', 'ù', 'ú', 'ü':
			to = "u"
		case 'ç':
			to = "c"
		case 'ñ':
			to = "n"
		case 'œ':
			to = "oe"
		default:
			continue
		}
		if written == 0 {
			b.Grow(len(t) + 4)
		}
		b.WriteString(t[written:i])
		b.WriteString(to)
		written = i + utf8.RuneLen(r)
	}
	if written == 0 {
		return t
	}
	b.WriteString(t[written:])
	return b.String()
}

// normQueryTerm normalises one term of a query. A term of ASCII letters alone keeps its English stem — the one the
// index holds — and is asked with its French and its Spanish stem beside it, as more terms of the text, which the
// word search ORs: so decision finds décisions, whose stem the index holds folded. Every other term is normTerm's.
func normQueryTerm(term string, rule NormRule) string {
	t := normTerm(term, rule)
	if rule < NormRuleStemLang {
		return t
	}
	w := strings.ToLower(term)
	if langOf(w) != wordEN {
		return t
	}
	fr, es := stemFR(w), stemES(w)
	if fr != t {
		t += " " + fr
	}
	if es != t && es != fr {
		t += " " + es
	}
	return t
}
