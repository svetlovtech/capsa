package postgres

import (
	"slices"
	"strings"
)

// The English stemmer of the normalised words: the published Snowball English algorithm — its regions, its steps
// in their order and its exceptional forms — written by hand from its definition, as the Russian one (stemRU)
// was. It runs on the twenty-six letters and the apostrophe, lower case: a term with anything else in it never
// reaches it (normTerm). Its test is the published vocabulary, every line (testdata/en_vocabulary.txt and
// testdata/en_stems.txt). The index stays the engine's: the stem is made before it, as the Russian one is.

// stemEN reduces an English word — lower case — to the stem its inflections share, as the published Snowball
// English stemmer does: running and runs give run. An exceptional form answers first and alone. A word of two
// letters or less is left as it is. An initial apostrophe goes, and a y that begins the word or follows a vowel
// counts as a consonant (Y) while the regions are marked and the steps run; it is y again at the end.
func stemEN(w string) string {
	if s, ok := enExceptional[w]; ok {
		return s
	}
	if len(w) < 3 {
		return w
	}
	b := []byte(w)
	yFound := false
	if b[0] == '\'' {
		b = b[1:]
	}
	if b[0] == 'y' {
		b[0], yFound = 'Y', true
	}
	for i := 1; i < len(b); i++ {
		if b[i] == 'y' && enVowel(b[i-1]) {
			b[i], yFound = 'Y', true
		}
	}
	// R1 begins after a prefix of its own or after the first consonant that follows a vowel, and R2 the same way
	// after R1; a region that never begins is the end of the word.
	p1, p2 := len(b), len(b)
	if r1 := enR1(b); r1 >= 0 {
		p1 = r1
		if r2 := enAfterPair(b, r1); r2 >= 0 {
			p2 = r2
		}
	}
	b = enStep0(b)
	b = enStep1a(b)
	b = enStep1b(b, p1)
	b = enStep1c(b)
	b = enStep2(b, p1)
	b = enStep3(b, p1, p2)
	b = enStep4(b, p2)
	b = enStep5(b, p1, p2)
	if yFound {
		for i, c := range b {
			if c == 'Y' {
				b[i] = 'y'
			}
		}
	}
	return string(b)
}

// enVowel reports whether a byte is a vowel of the stemmer: a, e, i, o, u, y.
func enVowel(c byte) bool { return strings.IndexByte("aeiouy", c) >= 0 }

// enR1Prefixes are the beginnings whose R1 is the rest of the word: words that share one and must not meet —
// generate and general, organ and organize.
var enR1Prefixes = []string{"gener", "commun", "arsen", "past", "univers", "later", "emerg", "organ", "inter"}

// enR1 is where a word's R1 region begins, or -1 when it never does.
func enR1(b []byte) int {
	for _, p := range enR1Prefixes {
		if strings.HasPrefix(string(b), p) {
			return len(p)
		}
	}
	return enAfterPair(b, 0)
}

// enAfterPair is the index after the first consonant that follows the first vowel from a position, or -1 when no
// vowel and consonant follow it.
func enAfterPair(b []byte, from int) int {
	i := from
	for i < len(b) && !enVowel(b[i]) {
		i++
	}
	for i < len(b) && enVowel(b[i]) {
		i++
	}
	if i == len(b) {
		return -1
	}
	return i + 1
}

// enEnds reports whether a word ends with a suffix.
func enEnds(b []byte, suffix string) bool {
	return len(b) >= len(suffix) && string(b[len(b)-len(suffix):]) == suffix
}

// enHasVowel reports whether a vowel stands anywhere in a word.
func enHasVowel(b []byte) bool { return slices.ContainsFunc(b, enVowel) }

// enStep0 removes the longest of an apostrophe's endings: ', 's and 's'.
func enStep0(b []byte) []byte {
	switch {
	case enEnds(b, "'s'"):
		return b[:len(b)-3]
	case enEnds(b, "'s"):
		return b[:len(b)-2]
	case enEnds(b, "'"):
		return b[:len(b)-1]
	}
	return b
}

// enStep1a takes the plural's and the third person's s: sses gives ss; ied and ies give i after more than one
// letter and ie otherwise, so cries gives cri and ties gives tie; an s goes when a vowel stands anywhere before
// the letter before it — so gas and this keep theirs; us and ss are left.
func enStep1a(b []byte) []byte {
	switch {
	case enEnds(b, "sses"):
		return append(b[:len(b)-4], "ss"...)
	case enEnds(b, "ied"), enEnds(b, "ies"):
		if len(b) > 4 {
			return b[:len(b)-2]
		}
		return b[:len(b)-1]
	case enEnds(b, "s") && !enEnds(b, "us") && !enEnds(b, "ss") && enHasVowel(b[:max(len(b)-2, 0)]):
		return b[:len(b)-1]
	}
	return b
}

// enStep1b takes the past's ed and the participle's ing. eed and eedly give ee in R1 — unless the word is
// succeed, exceed or proceed. Otherwise the ending goes when a vowel stands before it, and what remains (enAfterEd)
// ends in one of three ways. Before ing alone: dying, lying, tying and vying give die, and inning, outing,
// canning, herring, earring and evening lose nothing.
func enStep1b(b []byte, p1 int) []byte {
	switch {
	case enEnds(b, "eedly"), enEnds(b, "eed"):
		start := len(b) - len("eed")
		if enEnds(b, "eedly") {
			start = len(b) - len("eedly")
		}
		if start < p1 || slices.Contains([]string{"proc", "exc", "succ"}, string(b[:start])) {
			return b
		}
		return append(b[:start], "ee"...)
	}
	cut := 0
	for _, s := range []string{"ingly", "edly", "ing", "ed"} {
		if enEnds(b, s) {
			cut = len(s)
			break
		}
	}
	if cut == 0 {
		return b
	}
	stem := b[:len(b)-cut]
	if cut == len("ing") {
		if len(stem) == 2 && stem[1] == 'y' && !enVowel(stem[0]) {
			return append(stem[:1], "ie"...)
		}
		if slices.Contains([]string{"inn", "out", "cann", "herr", "earr", "even"}, string(stem)) {
			return b
		}
	}
	if !enHasVowel(stem) {
		return b
	}
	return enAfterEd(stem, p1)
}

// enDoubles are the double letters a word loses one of in step 1b.
const enDoubles = "bdfgmnprt"

// enAfterEd is what step 1b does once ed or ing is gone: a word ending in at, bl or iz takes an e; one ending in
// a double loses its last letter unless exactly a, e or o precedes the double — so add, egg and off stand; and one
// that ends where its R1 begins, in a short syllable, takes an e, so hop becomes hope.
func enAfterEd(b []byte, p1 int) []byte {
	n := len(b)
	switch {
	case enEnds(b, "at"), enEnds(b, "bl"), enEnds(b, "iz"):
		return append(b, 'e')
	case n >= 2 && strings.IndexByte(enDoubles, b[n-1]) >= 0 && b[n-2] == b[n-1]:
		if n != 3 || strings.IndexByte("aeo", b[0]) < 0 {
			return b[:n-1]
		}
	case len(b) == p1 && enShortSyllable(b):
		return append(b, 'e')
	}
	return b
}

// enShortSyllable reports whether a word ends in a short syllable: a vowel between two consonants — the first
// neither w, x nor Y — a vowel at the beginning of the word before a consonant, or the four letters past.
func enShortSyllable(b []byte) bool {
	n := len(b)
	switch {
	case n >= 3 && !enVowel(b[n-1]) && strings.IndexByte("wxY", b[n-1]) < 0 && enVowel(b[n-2]) && !enVowel(b[n-3]):
		return true // rap, trap, entrap
	case n == 2 && enVowel(b[0]) && !enVowel(b[1]):
		return true // at, on
	case enEnds(b, "past"):
		return true
	}
	return false
}

// enStep1c turns a final y or Y into i after a consonant that is not the first letter of the word: cry gives cri;
// by and say stand.
func enStep1c(b []byte) []byte {
	n := len(b)
	if n >= 3 && (b[n-1] == 'y' || b[n-1] == 'Y') && !enVowel(b[n-2]) {
		b[n-1] = 'i'
	}
	return b
}

// enRule is one replacement of a step: a suffix and what takes its place — nothing, when it goes.
type enRule struct{ suffix, by string }

// enStep2Table is step 2, longest first: a double suffix gives the single one it was made from, in R1.
var enStep2Table = []enRule{
	{"ization", "ize"}, {"ational", "ate"}, {"fulness", "ful"}, {"ousness", "ous"}, {"iveness", "ive"},
	{"tional", "tion"}, {"biliti", "ble"}, {"lessli", "less"},
	{"entli", "ent"}, {"ation", "ate"}, {"alism", "al"}, {"aliti", "al"}, {"ousli", "ous"}, {"iviti", "ive"},
	{"ogist", "og"}, {"fulli", "ful"},
	{"enci", "ence"}, {"anci", "ance"}, {"abli", "able"}, {"izer", "ize"}, {"ator", "ate"}, {"alli", "al"},
	{"bli", "ble"}, {"ogi", "og"},
	{"li", ""},
}

// enLongest gives the longest of a step's suffixes that a word ends with: when it is not in the step's region
// nothing shorter is tried. Here ogi gives og after l alone, and li goes after a letter that may end it.
func enStep2(b []byte, p1 int) []byte {
	n, by := enLongest(b, enStep2Table)
	if n == 0 || len(b)-n < p1 {
		return b
	}
	head, suffix := b[:len(b)-n], string(b[len(b)-n:])
	switch suffix {
	case "ogi":
		if !enEnds(head, "l") {
			return b
		}
		by = "og"
	case "li":
		if strings.IndexByte("cdeghkmnrt", head[len(head)-1]) < 0 {
			return b
		}
	}
	return append(head, by...)
}

// enStep3Table is step 3, longest first: the endings that give back the stem's own form, in R1.
var enStep3Table = []enRule{
	{"ational", "ate"}, {"tional", "tion"},
	{"alize", "al"}, {"icate", "ic"}, {"iciti", "ic"}, {"ative", ""},
	{"ical", "ic"}, {"ness", ""},
	{"ful", ""},
}

// enStep3 turns a word back towards its stem in R1; ative goes in R2 alone.
func enStep3(b []byte, p1, p2 int) []byte {
	n, by := enLongest(b, enStep3Table)
	if n == 0 || len(b)-n < p1 || (enEnds(b, "ative") && n == len("ative") && len(b)-n < p2) {
		return b
	}
	return append(b[:len(b)-n], by...)
}

// enStep4Table is step 4, longest first: the endings that go, in R2.
var enStep4Table = []enRule{
	{"ement", ""},
	{"ance", ""}, {"ence", ""}, {"able", ""}, {"ible", ""}, {"ment", ""},
	{"ant", ""}, {"ent", ""}, {"ism", ""}, {"ate", ""}, {"iti", ""}, {"ous", ""}, {"ive", ""}, {"ize", ""}, {"ion", ""},
	{"al", ""}, {"er", ""}, {"ic", ""},
}

// enStep4 takes an ending off in R2; ion goes after s or t alone.
func enStep4(b []byte, p2 int) []byte {
	n, _ := enLongest(b, enStep4Table)
	if n == 0 || len(b)-n < p2 {
		return b
	}
	head := b[:len(b)-n]
	if string(b[len(b)-n:]) == "ion" && !enEnds(head, "s") && !enEnds(head, "t") {
		return b
	}
	return head
}

// enStep5 ends the stemmer: an e goes in R2, or in R1 when no short syllable precedes it; an l goes in R2 after
// another l.
func enStep5(b []byte, p1, p2 int) []byte {
	n := len(b)
	// The stem without the letter the step asks about.
	n--
	switch {
	case enEnds(b, "e") && (n >= p2 || n >= p1 && !enShortSyllable(b[:n])):
		return b[:n]
	case enEnds(b, "ll") && n >= p2:
		return b[:n]
	}
	return b
}

// enLongest is the first of a step's suffixes that a word ends with — the longest, as the table is ordered — and
// what takes its place; 0 when none fits.
func enLongest(b []byte, table []enRule) (size int, by string) {
	for _, r := range table {
		if enEnds(b, r.suffix) {
			return len(r.suffix), r.by
		}
	}
	return 0, ""
}

// enExceptional are the forms the stemmer answers before its steps: the special ones, each with its stem, and the
// ones that never change.
var enExceptional = map[string]string{
	"skis": "ski", "skies": "sky",
	"idly": "idl", "gently": "gentl", "ugly": "ugli", "early": "earli", "only": "onli", "singly": "singl",
	"sky": "sky", "news": "news", "howe": "howe",
	"atlas": "atlas", "cosmos": "cosmos", "bias": "bias", "andes": "andes",
}

// stemENReady reports whether a term, lower case, is a word for the English stemmer: the letters a to z alone.
func stemENReady(t string) bool {
	for i := range t {
		if t[i] < 'a' || t[i] > 'z' {
			return false
		}
	}
	return t != ""
}
