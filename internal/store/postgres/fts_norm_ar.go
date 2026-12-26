package postgres

import (
	"strings"
	"unicode/utf8"
)

// The Arabic stemmer of the normalised words: the published Snowball Arabic algorithm — the normalisation of its
// letters, its checks, its suffixes in backward mode, its prefixes — written by hand from its definition
// (https://snowballstem.org/algorithms/arabic/stemmer.html and the language's snowball source, looked up on
// 2026-12-25), as the English one (stemEN), the Russian one (stemRU), the French one (stemFR) and the Spanish one
// (stemES) were. It works on runes: every length of the definition is in letters. The port was checked against the
// definition's reference implementation — the stemmer Snowball 3.2.1 generates from that source — on the words kept in
// testdata/ar_oracle.tsv: the two agree on every one but the table of departures (arDepartures), which is made of two
// rules of capsa's own, named at the verb's Step 2a and at articleTaken below.
//
// Three things are read as the reference implementation reads them, not as the page's wording suggests:
//   - len, in a test of the definition, is the length of the whole word as it stands when the test runs — after its
//     letters were normalised, the suffix or the prefix counted in — never of the part that precedes the match.
//   - a suffix the longest of its step that the word ends with is the one tried: its length's test failing fails the
//     step, and a shorter one is not tried in its place.
//   - the noun's third step reads the letter before the cursor, and the cursor stands one letter short of the end
//     where the step before it ended in next: there it is the second-to-last letter that the step reads.

// arHamzaCarriers are the letters that carry a hamza: the alef madda, the three alefs, the waw and the yeh.
const arHamzaCarriers = "آأؤإئ"

// stemAR reduces an Arabic word to the stem its forms share, as the published Snowball Arabic stemmer does: المكتبات
// and مكتبة give مكتب, الحيوانات and حيوان give حيوان. The word comes as the normaliser hands it over: its letters
// any of the script's, its diacritics in place. The definite article goes, the endings of the verbs and of the sound
// plurals go, the variants of alef are made one and the last hamza of a word stands on its own. The broken plurals —
// plurals — are not joined by any rule of endings: that is the stemmer's limit, named in the README.
func stemAR(word string) string {
	return stemARDepth(word, 0)
}

// arArticleDepth bounds the second rule: the article is taken at most this many times in one word. A word of the
// language carries one article; four is room for a typo, never a loop. Past it the remainder is stemmed by the
// definition alone, the eligibility check unchanged at every depth. Without the bound a word of many articles before
// a word — a query may carry thousands of letters — ran the definition once per article: work that grew with the
// square of the word's length before any SQL was sent.
const arArticleDepth = 4

// stemARDepth is stemAR where the article has been taken depth times in the word already.
func stemARDepth(word string, depth int) string {
	a := arStem{w: []rune(word), noun: true, verb: true}
	a.checks()
	a.normalizePre()
	// The word without its article, for the second rule: kept where ال stands at its start, nothing elsewhere.
	var bare string
	if a.startsWith("ال") {
		bare = string(a.w[2:])
	}
	a.suffixes()
	a.prefixes()
	a.normalizePost()
	if a.articleTaken && depth < arArticleDepth {
		return stemARDepth(bare, depth+1) // the second rule: the remainder is stemmed as the bare word
	}
	return string(a.w)
}

// arStem is a word under the stemmer's hands: its letters, what the checks said of it, and — in the backward block —
// the cursor: the suffixes are read ending there, and next moves it one letter toward the start.
type arStem struct {
	w            []rune
	c            int
	noun         bool
	verb         bool
	isDefined    bool
	articleTaken bool
}

// articleTaken is the mark of the second rule of capsa's own: the prefixes' step took ال at the word's start. Where ال
// stands there and the definition's prefixes' step would take it — Prefix_Step3a_Noun's len > 4, the limit less the
// cursor at the word's start, read as the reference reads it once the endings went — stemAR stems the word without its
// article as the bare word: stem(الX) is stem(X), by construction. The published algorithm counts the article's letters
// in every length: الحيوان, seven with them, lost its ن by the noun's Step 1b and its ا by Step 2a where حيوان, five,
// kept both, so a word asked with its article did not meet itself without it. No length is recounted: every len stays
// the definition's. Where the definition refuses the article — four letters or fewer stand where the prefixes' step
// reads — the word keeps the stem the definition gives; لل, بال and كال are the definition's, as they stood.

// arLen is the number of letters of a suffix or a prefix of the definition, written as a string.
func arLen(s string) int { return utf8.RuneCountInString(s) }

// arEndsWith reports whether the word ends with s at the cursor — the cursor at its end, the end of the word.
func (a *arStem) arEndsWith(s string) bool {
	n := arLen(s)
	if a.c < n {
		return false
	}
	i := a.c - n
	for _, r := range s {
		if a.w[i] != r {
			return false
		}
		i++
	}
	return true
}

// arCut takes the n letters that end at the cursor off the word.
func (a *arStem) arCut(n int) {
	a.w = append(a.w[:a.c-n], a.w[a.c:]...)
	a.c -= n
}

// arNext is the definition's next, in backward mode: the cursor moves one letter toward the start, and fails at the
// start of the word.
func (a *arStem) arNext() bool {
	if a.c == 0 {
		return false
	}
	a.c--
	return true
}

// checks is Checks1, on the word as it came: بال, كال, ال and لل at its start say it is a defined noun — and not a
// verb, so the verb's endings are never tried on it. A word of fewer than five letters with the first two, or four
// with the others, is left as it was read.
func (a *arStem) checks() {
	defined := false
	switch {
	case a.startsWith("بال"), a.startsWith("كال"):
		defined = len(a.w) > 4
	case a.startsWith("ال"), a.startsWith("لل"):
		defined = len(a.w) > 3
	}
	if defined {
		a.noun, a.verb, a.isDefined = true, false, true
	}
}

// startsWith reports whether s stands at the start of the word.
func (a *arStem) startsWith(s string) bool {
	i := 0
	for _, r := range s {
		if i >= len(a.w) || a.w[i] != r {
			return false
		}
		i++
	}
	return true
}

// normalizePre is Normalize_pre: every letter of the word is made the one the stemmer works by. The vocalisation
// goes — the eight diacritics and the tatweel —, the Hindu-Arabic digits become the Latin ones, the shaped forms of
// the presentation block (U+FE70 to U+FEFF) become their letters, and the ligatures of lam and alef become the two
// letters. A letter the definition does not name stands as it is.
func (a *arStem) normalizePre() {
	// A ligature becomes two letters: written in place, the second would be read again for the letter it covered.
	out := a.w[:0]
	for _, r := range a.w {
		if s, ok := arShaped[r]; ok && arLen(s) == 2 {
			out = make([]rune, 0, len(a.w)+2)
			break
		}
	}
	for _, r := range a.w {
		switch {
		case r >= 0x0660 && r <= 0x0669:
			r = '0' + r - 0x0660
			out = append(out, r)
			continue
		case r >= 0x064B && r <= 0x0652, r == 0x0640:
			continue
		}
		if s, ok := arShaped[r]; ok {
			for _, x := range s {
				out = append(out, x)
			}
			continue
		}
		out = append(out, r)
	}
	a.w = out
}

// arShaped is the presentation block's letter to the letter it is a form of: the isolated, the final, the initial and
// the medial shape of a letter to the letter; the four ligatures of lam and alef to the two letters. The shaped forms
// the definition does not name (U+FE70 to U+FE7F) are not here and stand as they are.
var arShaped = map[rune]string{
	0xFE80: "ء",
	0xFE81: "آ", 0xFE82: "آ",
	0xFE83: "أ", 0xFE84: "أ",
	0xFE87: "إ", 0xFE88: "إ",
	0xFE89: "ئ", 0xFE8A: "ئ", 0xFE8B: "ئ", 0xFE8C: "ئ",
	0xFE85: "ؤ", 0xFE86: "ؤ",
	0xFE8D: "ا", 0xFE8E: "ا",
	0xFE8F: "ب", 0xFE90: "ب", 0xFE91: "ب", 0xFE92: "ب",
	0xFE93: "ة", 0xFE94: "ة",
	0xFE95: "ت", 0xFE96: "ت", 0xFE97: "ت", 0xFE98: "ت",
	0xFE99: "ث", 0xFE9A: "ث", 0xFE9B: "ث", 0xFE9C: "ث",
	0xFE9D: "ج", 0xFE9E: "ج", 0xFE9F: "ج", 0xFEA0: "ج",
	0xFEA1: "ح", 0xFEA2: "ح", 0xFEA3: "ح", 0xFEA4: "ح",
	0xFEA5: "خ", 0xFEA6: "خ", 0xFEA7: "خ", 0xFEA8: "خ",
	0xFEA9: "د", 0xFEAA: "د",
	0xFEAB: "ذ", 0xFEAC: "ذ",
	0xFEAD: "ر", 0xFEAE: "ر",
	0xFEAF: "ز", 0xFEB0: "ز",
	0xFEB1: "س", 0xFEB2: "س", 0xFEB3: "س", 0xFEB4: "س",
	0xFEB5: "ش", 0xFEB6: "ش", 0xFEB7: "ش", 0xFEB8: "ش",
	0xFEB9: "ص", 0xFEBA: "ص", 0xFEBB: "ص", 0xFEBC: "ص",
	0xFEBD: "ض", 0xFEBE: "ض", 0xFEBF: "ض", 0xFEC0: "ض",
	0xFEC1: "ط", 0xFEC2: "ط", 0xFEC3: "ط", 0xFEC4: "ط",
	0xFEC5: "ظ", 0xFEC6: "ظ", 0xFEC7: "ظ", 0xFEC8: "ظ",
	0xFEC9: "ع", 0xFECA: "ع", 0xFECB: "ع", 0xFECC: "ع",
	0xFECD: "غ", 0xFECE: "غ", 0xFECF: "غ", 0xFED0: "غ",
	0xFED1: "ف", 0xFED2: "ف", 0xFED3: "ف", 0xFED4: "ف",
	0xFED5: "ق", 0xFED6: "ق", 0xFED7: "ق", 0xFED8: "ق",
	0xFED9: "ك", 0xFEDA: "ك", 0xFEDB: "ك", 0xFEDC: "ك",
	0xFEDD: "ل", 0xFEDE: "ل", 0xFEDF: "ل", 0xFEE0: "ل",
	0xFEE1: "م", 0xFEE2: "م", 0xFEE3: "م", 0xFEE4: "م",
	0xFEE5: "ن", 0xFEE6: "ن", 0xFEE7: "ن", 0xFEE8: "ن",
	0xFEE9: "ه", 0xFEEA: "ه", 0xFEEB: "ه", 0xFEEC: "ه",
	0xFEED: "و", 0xFEEE: "و",
	0xFEEF: "ى", 0xFEF0: "ى",
	0xFEF1: "ي", 0xFEF2: "ي", 0xFEF3: "ي", 0xFEF4: "ي",
	0xFEF5: "لآ", 0xFEF6: "لآ",
	0xFEF7: "لأ", 0xFEF8: "لأ",
	0xFEF9: "لإ", 0xFEFA: "لإ",
	0xFEFB: "لا", 0xFEFC: "لا",
}

// suffixes is the backward block: the endings of the verb where the checks left it one, else the endings of the noun,
// else the alef maqsura — read where neither of the two took anything, at the end of the word as it stands. The cursor
// begins at the end of the word, and at the end again where the second block is tried.
func (a *arStem) suffixes() {
	a.c = len(a.w)
	if a.verb && a.arVerb() {
		return
	}
	a.c = len(a.w)
	if !a.noun || !a.arNoun() {
		a.arAlefMaqsura()
	}
}

// arVerb is the verb's half of the backward block. It says whether one of its ways took anything: a pronoun's ending
// off a verb, then — as the definition's atleast 1 asks — one of the second steps or next; or else one of the second
// steps alone.
func (a *arStem) arVerb() bool {
	// (atleast 1 Suffix_Verb_Step1) ( Suffix_Verb_Step2a or Suffix_Verb_Step2c or next)
	took := false
	for a.arVerbStep1() {
		took = true
	}
	if took {
		if !a.arVerbStep2a() && !a.arVerbStep2c() {
			a.arNext()
		}
		return true
	}
	// or Suffix_Verb_Step2b, or Suffix_Verb_Step2a
	return a.arVerbStep2b() || a.arVerbStep2a()
}

// arCutIf takes the last n letters before the cursor off when the whole word is atLeast letters or more — the
// definition's test on len, made before the cut — and says whether anything went.
func (a *arStem) arCutIf(atLeast, n int) bool {
	if len(a.w) < atLeast {
		return false
	}
	a.arCut(n)
	return true
}

// arVerbStep1 is Suffix_Verb_Step1: a pronoun's ending off a verb — ه and ك of a word of four letters, نا ها كم هم كن
// هن ني of five, كما هما كمو of six —, the longest that the word ends with the one tried.
func (a *arStem) arVerbStep1() bool {
	switch {
	case a.arEndsWith("كما"), a.arEndsWith("هما"), a.arEndsWith("كمو"):
		return a.arCutIf(6, 3)
	case a.arEndsWith("نا"), a.arEndsWith("ها"), a.arEndsWith("كم"), a.arEndsWith("هم"),
		a.arEndsWith("كن"), a.arEndsWith("هن"), a.arEndsWith("ني"):
		return a.arCutIf(5, 2)
	case a.arEndsWith("ه"), a.arEndsWith("ك"):
		return a.arCutIf(4, 1)
	}
	return false
}

// arVerbStep2a is Suffix_Verb_Step2a: the verb's own endings — ا and ي and ن, and ت, of a word of four letters; تا نا
// تن of five; ان ون ين and تما of six.
//
// One rule stands beside the definition here, capsa's own: the final ت does not go where an alif stands before it and
// the word is five letters or more. By the definition alone the ت of every sound plural in ات without the article
// goes — قرارات gave قرارا, and the plural never met its singular قرار — because the verb's step runs before the
// noun's and never reaches the ات it should have cut. With the rule the verb's step fails there, the noun's Step 2b
// takes the ات whole, and قرار meets قرارات, as مقابلة meets مقابلات. Nothing else is touched: a verb has no such
// ending — the feminine past ends in ت alone or in تم, تن — and the feminine forms are pinned as the definition
// stems them. The words the rule changes against the reference implementation are arDepartures', and no others.
func (a *arStem) arVerbStep2a() bool {
	switch {
	case a.arEndsWith("تما"):
		return a.arCutIf(6, 3)
	case a.arEndsWith("ان"), a.arEndsWith("ون"), a.arEndsWith("ين"):
		return a.arCutIf(6, 2)
	case a.arEndsWith("تا"), a.arEndsWith("نا"), a.arEndsWith("تن"):
		return a.arCutIf(5, 2)
	case a.arEndsWith("ت"):
		if a.c >= 2 && len(a.w) >= 5 && a.w[a.c-2] == 'ا' {
			return false // the rule: ات of a sound plural is the noun's, cut whole by its Step 2b
		}
		return a.arCutIf(4, 1)
	case a.arEndsWith("ا"), a.arEndsWith("ن"), a.arEndsWith("ي"):
		return a.arCutIf(4, 1)
	}
	return false
}

// arVerbStep2b is Suffix_Verb_Step2b: وا and تم off a word of five letters or more.
func (a *arStem) arVerbStep2b() bool {
	if a.arEndsWith("وا") || a.arEndsWith("تم") {
		return a.arCutIf(5, 2)
	}
	return false
}

// arVerbStep2c is Suffix_Verb_Step2c: و off a word of four letters, تمو off one of six.
func (a *arStem) arVerbStep2c() bool {
	switch {
	case a.arEndsWith("تمو"):
		return a.arCutIf(6, 3)
	case a.arEndsWith("و"):
		return a.arCutIf(4, 1)
	}
	return false
}

// arNoun is the noun's half of the backward block: one of its ways is tried, then the third step. The ways, in their
// order: the feminine ة; a pronoun's ending and what follows it, of a word the article does not define; the ن of a
// word of six letters and what follows it; the last ا و ي of a word the article does not define; the ات of a sound
// plural. Each way is tried at the end of the word as it stands. It says whether anything went: where no way took
// anything, only the third step can.
func (a *arStem) arNoun() bool {
	switch {
	case a.arNounStep2c2():
	case !a.isDefined && a.arNounStep1a() && (a.arNounAfter1() || a.arNext()):
	case a.arNounStep1b() && a.arNounAfter1():
	default:
		a.c = len(a.w)
		if !a.arNounLast() {
			return a.arNounStep3()
		}
	}
	a.arNounStep3()
	return true
}

// arNounStep2c2 is Suffix_Noun_Step2c2: the feminine ة off a word of four letters or more.
func (a *arStem) arNounStep2c2() bool {
	return a.arEndsWith("ة") && a.arCutIf(4, 1)
}

// arNounStep1a is Suffix_Noun_Step1a: a pronoun's ending off a noun — ي ك ه of a word of four letters, نا كم ها هن هم
// of five, كما هما of six.
func (a *arStem) arNounStep1a() bool {
	switch {
	case a.arEndsWith("كما"), a.arEndsWith("هما"):
		return a.arCutIf(6, 3)
	case a.arEndsWith("نا"), a.arEndsWith("كم"), a.arEndsWith("ها"), a.arEndsWith("هن"), a.arEndsWith("هم"):
		return a.arCutIf(5, 2)
	case a.arEndsWith("ي"), a.arEndsWith("ك"), a.arEndsWith("ه"):
		return a.arCutIf(4, 1)
	}
	return false
}

// arNounAfter1 is what follows a pronoun's ending in two of the noun's ways: Suffix_Noun_Step2a or Step2b or Step2c1,
// each tried at the end of the word the pronoun's ending left.
func (a *arStem) arNounAfter1() bool {
	if a.arNounStep2a() {
		return true
	}
	return a.arNounStep2b() || a.arNounStep2c1()
}

// arNounLast is the noun's last two ways: the last ا و ي of a word the article does not define, else the ات.
func (a *arStem) arNounLast() bool {
	if !a.isDefined && a.arNounStep2a() {
		return true
	}
	return a.arNounStep2b()
}

// arNounStep2a is Suffix_Noun_Step2a: the last ا, و or ي off a word of five letters or more.
func (a *arStem) arNounStep2a() bool {
	if a.arEndsWith("ا") || a.arEndsWith("و") || a.arEndsWith("ي") {
		return a.arCutIf(5, 1)
	}
	return false
}

// arNounStep2b is Suffix_Noun_Step2b: ات, the ending of a sound plural, off a word of five letters or more —
// مقابلات gives مقابل, as مقابلة does by its ة.
func (a *arStem) arNounStep2b() bool {
	return a.arEndsWith("ات") && a.arCutIf(5, 2)
}

// arNounStep2c1 is Suffix_Noun_Step2c1: the final ت off a word of four letters or more.
func (a *arStem) arNounStep2c1() bool {
	return a.arEndsWith("ت") && a.arCutIf(4, 1)
}

// arNounStep1b is Suffix_Noun_Step1b: the ن off a word of six letters or more.
func (a *arStem) arNounStep1b() bool {
	return a.arEndsWith("ن") && a.arCutIf(6, 1)
}

// arNounStep3 is Suffix_Noun_Step3, the yeh of relation (ya' nisbiya), off a word of three letters or more. It is
// read ending at the cursor: where the way before ended in next, the cursor is one letter short of the end, and the
// letter read is the second-to-last. It says whether the yeh went.
func (a *arStem) arNounStep3() bool {
	if a.c > 0 && len(a.w) >= 3 && a.w[a.c-1] == 'ي' {
		a.arCut(1)
		return true
	}
	return false
}

// arAlefMaqsura is Suffix_All_alef_maqsura: a word ending in the alef maqsura ends in yeh instead — a spelling the
// definition takes for an error of the yeh.
func (a *arStem) arAlefMaqsura() {
	if a.c > 0 && a.w[a.c-1] == 'ى' {
		a.w[a.c-1] = 'ي'
	}
}

// stands reports whether s stands at the cursor p, forward.
func (a *arStem) stands(p int, s string) bool {
	i := p
	for _, r := range s {
		if i >= len(a.w) || a.w[i] != r {
			return false
		}
		i++
	}
	return true
}

// cutAt takes n letters off the word from the cursor p, forward.
func (a *arStem) cutAt(p, n int) { a.w = append(a.w[:p], a.w[p+n:]...) }

// prefixes is the forward block, read from the start of the word: at most one of the verb's first prefixes — two
// alefs with a hamza made one —, the و or ف of a word of four letters, and one of the third: the article of a defined
// noun, a noun's ب, or a verb's س or its است.
func (a *arStem) prefixes() {
	p := 0
	// try Prefix_Step1: أأ and أؤ give أ, أآ gives آ, أا gives ا, أإ gives إ, of a word of four letters or more; the
	// cursor stands after the one alef.
	if len(a.w) > 3 && a.w[0] == 'أ' {
		switch a.w[1] {
		case 'أ', 'ؤ':
			a.w[0], a.w, p = 'أ', a.w[1:], 1
		case 'آ', 'ا', 'إ':
			a.w[0], a.w, p = a.w[1], a.w[1:], 1
		}
	}
	// try Prefix_Step2: the و and the ف of a word of four letters or more go where no ا follows.
	if p < len(a.w) && len(a.w) > 3 && (a.w[p] == 'و' || a.w[p] == 'ف') && (p+1 == len(a.w) || a.w[p+1] != 'ا') {
		a.cutAt(p, 1)
	}
	// Prefix_Step3a_Noun: بال and كال of a word of six letters, ال and لل of five.
	if (a.stands(p, "بال") || a.stands(p, "كال")) && len(a.w) > 5 {
		a.cutAt(p, 3)
		return
	}
	if (a.stands(p, "ال") || a.stands(p, "لل")) && len(a.w) > 4 {
		if p == 0 && a.stands(0, "ال") {
			a.articleTaken = true
		}
		a.cutAt(p, 2)
		return
	}
	// or (is_noun Prefix_Step3b_Noun): با of a noun is no verb's prefix and stands; بب and كك are made one letter, ب
	// goes, of a word of four letters or more.
	if a.noun {
		switch {
		case a.stands(p, "با"):
			return
		case a.stands(p, "بب") && len(a.w) >= 4:
			a.cutAt(p+1, 1)
			return
		case a.stands(p, "كك") && len(a.w) >= 4:
			a.cutAt(p+1, 1)
			return
		case p < len(a.w) && a.w[p] == 'ب' && len(a.w) >= 4:
			a.cutAt(p, 1)
			return
		}
	}
	if !a.verb {
		return
	}
	// try Prefix_Step3_Verb: the س of the future goes before ي, ت, ن and أ, of a word of five letters or more.
	if p+1 < len(a.w) && a.w[p] == 'س' && len(a.w) > 4 {
		switch a.w[p+1] {
		case 'ي', 'ت', 'ن', 'أ':
			a.cutAt(p, 1)
			p++
		}
	}
	// Prefix_Step4_Verb: تست, نست and يست give است, of a word of five letters or more.
	if (a.stands(p, "تست") || a.stands(p, "نست") || a.stands(p, "يست")) && len(a.w) > 4 {
		a.w[p] = 'ا'
	}
}

// normalizePost is Normalize_post: a last letter that carries a hamza — آ أ إ ؤ ئ — is made the hamza alone (ء), and
// every other carrier its base: آ أ إ give ا, ؤ gives و, ئ gives ي.
func (a *arStem) normalizePost() {
	if n := len(a.w); n > 0 && strings.ContainsRune(arHamzaCarriers, a.w[n-1]) {
		a.w[n-1] = 'ء'
	}
	for i, r := range a.w {
		switch r {
		case 'آ', 'أ', 'إ':
			a.w[i] = 'ا'
		case 'ؤ':
			a.w[i] = 'و'
		case 'ئ':
			a.w[i] = 'ي'
		}
	}
}
