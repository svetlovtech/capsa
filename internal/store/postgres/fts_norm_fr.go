package postgres

import "strings"

// stemFR reduces a French word — lower case, a to z — to the stem its inflections share, as the published Snowball
// French stemmer does (https://snowballstem.org/algorithms/french/stemmer.html, looked up on 2026-12-25). It runs
// on the letters a to z alone: the normaliser folds a French word's diacritics before the word comes here, on the
// index's side and on the query's alike, so an accented word and the same typed without its accents give one stem.
// The regions are marked on the whole word first. The endings of a step are tried as the definition's among reads
// them — the longest that ends the word, and its condition; a failing condition fails the step, and a shorter
// ending is not tried. The elisions are never seen: a term has no apostrophe. The marks of accented letters —
// the diaeresis, the é the last step unaccents — are nothing once the fold has run.
func stemFR(w string) string {
	b := []byte(w)
	frPrelude(b)
	s := string(b)
	pv, p1, p2 := frRegions(s)
	s, done := frStandardSuffix(s, pv, p1, p2)
	if !done {
		if s, done = frIVerbSuffix(s, pv); !done {
			s, done = frVerbSuffix(s, pv, p2)
		}
	}
	if done {
		if strings.HasSuffix(s, "Y") {
			s = s[:len(s)-1] + "i"
		}
	} else {
		s = frResidualSuffix(s, pv, p2)
	}
	return frLower.Replace(frUnDouble(s))
}

// frVowel reports whether a byte is a vowel of the stemmer: a, e, i, o, u, y.
func frVowel(c byte) bool { return strings.IndexByte("aeiouy", c) >= 0 }

// frPrelude marks the letters the steps read: a u or an i after a vowel and before one as U and I, a y after a
// vowel or before one as Y, and the u of qu as U — the definition's prelude. The marks are capital letters, no
// vowels to frVowel. One run left to right gives what the definition's repeat gives: a mark only takes a vowel
// away, so no mark depends on one made after it. The diaeresis marks are nothing once the fold has run.
func frPrelude(b []byte) {
	for i := 0; i+1 < len(b); i++ {
		switch {
		case frVowel(b[i]) && (b[i+1] == 'u' || b[i+1] == 'i'):
			if i+2 < len(b) && frVowel(b[i+2]) {
				b[i+1] -= ' '
			}
		case frVowel(b[i]) && b[i+1] == 'y':
			b[i+1] = 'Y'
		case b[i] == 'y' && frVowel(b[i+1]):
			b[i] = 'Y'
		case b[i] == 'q' && b[i+1] == 'u':
			b[i+1] = 'U'
		}
	}
}

// frPast answers the index after the first vowel — or the first consonant, when vowel is false — at or after
// from; -1 when there is none.
func frPast(w string, from int, vowel bool) int {
	for i := from; i < len(w); i++ {
		if frVowel(w[i]) == vowel {
			return i + 1
		}
	}
	return -1
}

// frRegions marks RV, R1 and R2. RV begins after the third letter when the word opens with two vowels, or with
// par, col, tap, or ni before a vowel; else after the first vowel that is not the first letter. R1 begins after
// the first vowel that meets a consonant, R2 the same again from R1. A region that never begins stands at the end.
func frRegions(w string) (pv, p1, p2 int) {
	pv, p1, p2 = len(w), len(w), len(w)
	switch {
	case len(w) >= 3 && frVowel(w[0]) && frVowel(w[1]):
		pv = 3
	case len(w) >= 3 && (w[:3] == "par" || w[:3] == "col" || w[:3] == "tap" || (w[:2] == "ni" && frVowel(w[2]))):
		pv = 3
	default:
		if i := frPast(w, 1, true); i >= 0 {
			pv = i
		}
	}
	if a := frPast(w, 0, true); a >= 0 {
		if b := frPast(w, a, false); b >= 0 {
			p1 = b
			if c := frPast(w, p1, true); c >= 0 {
				if d := frPast(w, c, false); d >= 0 {
					p2 = d
				}
			}
		}
	}
	return pv, p1, p2
}

// frLongest answers the length of the longest of sufs that ends w and begins at or after from; 0 when none does.
// A list is read whole, as the definition's among reads its: the longest match alone is the one to act on.
func frLongest(w string, from int, sufs []string) int {
	n := 0
	for _, s := range sufs {
		if len(s) > n && len(w)-len(s) >= from && strings.HasSuffix(w, s) {
			n = len(s)
		}
	}
	return n
}

// frIVerbSuffix is step 2a: the endings of the forms of the second and the third groups, in RV, removed when the
// letter before them is a consonant. It answers the word and whether an ending went.
func frIVerbSuffix(w string, pv int) (string, bool) {
	n := frLongest(w, pv, frIVerbEndings)
	if n == 0 || n == len(w) || frVowel(w[len(w)-n-1]) {
		return w, false
	}
	return w[:len(w)-n], true
}

// frIVerbEndings are the endings of step 2a, each of them a to z: the circumflex of îmes, ît, îtes is folded.
var frIVerbEndings = []string{
	"imes", "it", "ites", "i", "ie", "ies", "ir", "ira", "irai", "iraient", "irais", "irait", "iras", "irent",
	"irez", "iriez", "irions", "irons", "iront", "is", "issaient", "issais", "issait", "issant", "issante",
	"issantes", "issants", "isse", "issent", "isses", "issez", "issiez", "issions", "issons",
}

// frEnding is an ending of a table with what its step does to it.
type frEnding struct {
	suffix string
	kind   uint8
}

// What step 2b does with an ending it matched in RV.
const (
	frVerbIons uint8 = iota // removed when it begins in R2.
	frVerbEr                // removed.
	frVerbA                 // removed, then an e that stands in RV before it.
	frVerbAis               // removed, unless al — one letter from the start —, auv or epl stands before it.
	frVerbEais              // removed.
)

// frVerbEndings are the endings of step 2b, each a to z: the accents of é, è and â are folded. The definition's
// é, ée, ées, és are not here on purpose: folded to e, ee, ees, es, they would cut every word that so ends
// before the residual step could, and so give premiere the stem premier while premier gives premi. A word that
// ends in e is left to the residual step, which removes it.
var frVerbEndings = []frEnding{
	{"ions", frVerbIons},
	{"erent", frVerbEr}, {"er", frVerbEr}, {"era", frVerbEr}, {"erai", frVerbEr}, {"eraient", frVerbEr},
	{"erais", frVerbEr}, {"erait", frVerbEr}, {"eras", frVerbEr}, {"erez", frVerbEr}, {"eriez", frVerbEr},
	{"erions", frVerbEr}, {"erons", frVerbEr}, {"eront", frVerbEr}, {"ez", frVerbEr}, {"iez", frVerbEr},
	{"ames", frVerbA}, {"at", frVerbA}, {"ates", frVerbA}, {"a", frVerbA}, {"ai", frVerbA}, {"aient", frVerbA},
	{"ait", frVerbA}, {"ant", frVerbA}, {"ante", frVerbA}, {"antes", frVerbA}, {"ants", frVerbA}, {"as", frVerbA},
	{"asse", frVerbA}, {"assent", frVerbA}, {"asses", frVerbA}, {"assiez", frVerbA}, {"assions", frVerbA},
	{"ais", frVerbAis}, {"aise", frVerbAis}, {"aises", frVerbAis},
	{"eais", frVerbEais},
}

// frMatch answers the ending of the table that ends w and begins at or after from — the longest when more than
// one does — and its length; nil when none does. A list is read whole, as the definition's among reads it.
func frMatch(w string, from int, table []frEnding) (hit *frEnding, end int) {
	var found *frEnding
	n := 0
	for i := range table {
		e := &table[i]
		if len(e.suffix) > n && len(w)-len(e.suffix) >= from && strings.HasSuffix(w, e.suffix) {
			found, n = e, len(e.suffix)
		}
	}
	return found, n
}

// frVerbSuffix is step 2b: the endings of the forms of the first group, and ions, in RV. It answers the word and
// whether an ending went. An ending matched whose condition fails brings the step down: a shorter one is not tried.
func frVerbSuffix(w string, pv, p2 int) (string, bool) {
	e, n := frMatch(w, pv, frVerbEndings)
	if e == nil {
		return w, false
	}
	cut := len(w) - n
	before := w[max(cut-3, 0):cut]
	switch e.kind {
	case frVerbIons:
		if cut < p2 {
			return w, false
		}
	case frVerbAis:
		if (cut == 3 && w[1:3] == "al") || before == "auv" || before == "epl" {
			return w, false
		}
	}
	stem := w[:cut]
	if e.kind == frVerbA && strings.HasSuffix(stem, "e") && len(stem) > pv {
		stem = stem[:len(stem)-1]
	}
	return stem, true
}

// What step 2 does with an ending it matched. The three that fail force the step to fail: the verb endings are
// tried on the word as they left it.
const (
	frStdR2       uint8 = iota // removed when it begins in R2.
	frStdTrice                 // removed in R2, then ic — in R2 — removed, or iqU put for it.
	frStdLog                   // in R2, log put for it.
	frStdU                     // in R2, u put for it.
	frStdEnt                   // in R2, ent put for it.
	frStdEment                 // removed in RV, then the endings of its own table, each as it says.
	frStdIte                   // removed in R2, then the endings of its own table, each as it says.
	frStdIf                    // removed in R2, then at in R2 removed, then ic removed in R2 or iqU put for it.
	frStdEaux                  // eau put for it.
	frStdAux                   // in R1, al put for it.
	frStdOux                   // ou put for it when b, h, j, l, n or p stands before it.
	frStdEuse                  // removed in R2, or eux put for it in R1.
	frStdIssement              // removed in R1 when a consonant stands before it.
	frStdAmment                // in RV, ant put for it, and the step fails.
	frStdEmment                // in RV, ent put for it, and the step fails.
	frStdMent                  // removed when a vowel in RV stands before it, and the step fails.
)

// frStdEndingsA is the first half of the endings of the standard step.
var frStdEndingsA = []frEnding{
	{"ance", frStdR2}, {"iqUe", frStdR2}, {"isme", frStdR2}, {"able", frStdR2}, {"iste", frStdR2},
	{"eux", frStdR2}, {"ances", frStdR2}, {"iqUes", frStdR2}, {"ismes", frStdR2}, {"ables", frStdR2},
	{"istes", frStdR2},
	{"atrice", frStdTrice}, {"ateur", frStdTrice}, {"ation", frStdTrice}, {"atrices", frStdTrice},
	{"ateurs", frStdTrice}, {"ations", frStdTrice},
	{"logie", frStdLog}, {"logies", frStdLog},
	{"usion", frStdU}, {"ution", frStdU}, {"usions", frStdU}, {"utions", frStdU},
	{"ence", frStdEnt}, {"ences", frStdEnt},
}

// frStdEndingsB is the second half of the endings of the standard step, and frStdEndings the whole of it.
var frStdEndingsB = []frEnding{
	{"ement", frStdEment}, {"ements", frStdEment},
	{"ite", frStdIte}, {"ites", frStdIte},
	{"if", frStdIf}, {"ive", frStdIf}, {"ifs", frStdIf}, {"ives", frStdIf},
	{"eaux", frStdEaux},
	{"aux", frStdAux},
	{"oux", frStdOux},
	{"euse", frStdEuse}, {"euses", frStdEuse},
	{"issement", frStdIssement}, {"issements", frStdIssement},
	{"amment", frStdAmment},
	{"emment", frStdEmment},
	{"ment", frStdMent}, {"ments", frStdMent},
}

var frStdEndings = append(append([]frEnding{}, frStdEndingsA...), frStdEndingsB...)

// frIf answers s and true when yes holds, else w and false.
func frIf(s, w string, yes bool) (string, bool) {
	if yes {
		return s, true
	}
	return w, false
}

// frStdPut answers what the standard step puts for an ending in place of it.
func frStdPut(kind uint8) string {
	switch kind {
	case frStdLog:
		return "log"
	case frStdU:
		return "u"
	case frStdAmment:
		return "ant"
	}
	return "ent"
}

// frStandardSuffix is the standard step: the endings of nouns, adjectives and adverbs. It answers the word and
// whether the step succeeded. An ending matched whose condition fails brings the step down; three of them fail it on
// purpose after they changed the word, and answer the word as they left it. A vowel that stands before an ending
// is looked for in RV: the test of the definition, v RV.
func frStandardSuffix(w string, pv, p1, p2 int) (string, bool) {
	e, n := frMatch(w, 0, frStdEndings)
	if e == nil {
		return w, false
	}
	cut := len(w) - n
	stem, before := w[:cut], cut > 0 && frVowel(w[cut-1])
	switch e.kind {
	case frStdR2:
		return frIf(stem, w, cut >= p2)
	case frStdTrice:
		return frIf(frStdIc(stem, p2), w, cut >= p2)
	case frStdLog, frStdU, frStdEnt:
		return frIf(stem+frStdPut(e.kind), w, cut >= p2)
	case frStdEment:
		return frIf(frStdEmentTail(stem, pv, p1, p2), w, cut >= pv)
	case frStdIte:
		return frIf(frStdIteTail(stem, p2), w, cut >= p2)
	case frStdIf:
		return frIf(frStdIfTail(stem, p2), w, cut >= p2)
	case frStdEaux:
		return stem + "eau", true
	case frStdAux:
		return frIf(stem+"al", w, cut >= p1)
	case frStdOux:
		return frIf(stem+"ou", w, cut > 0 && strings.IndexByte("bhjlnp", w[cut-1]) >= 0)
	case frStdEuse:
		if cut >= p2 {
			return stem, true
		}
		return frIf(stem+"eux", w, cut >= p1)
	case frStdIssement:
		return frIf(stem, w, cut >= p1 && cut > 0 && !before)
	case frStdAmment, frStdEmment:
		if cut >= pv {
			return stem + frStdPut(e.kind), false
		}
	case frStdMent:
		if cut > 0 && cut > pv && before {
			return stem, false
		}
	}
	return w, false
}

// What a tail does with the ending of its own table: each is tried, and a condition that fails leaves the word.
const (
	frTailAt   uint8 = 16 + iota // removed in R2, then at — in R2 — removed before it.
	frTailEus                    // removed in R2, or eux put for it in R1.
	frTailIer                    // in RV, i put for it.
	frTailAbil                   // removed in R2, or abl put for it.
	frTailIc                     // removed in R2, or iqU put for it.
)

// The endings of the tail of ement, and of the tail of ite.
var (
	frStdEmentEndings = []frEnding{
		{"iv", frTailAt}, {"eus", frTailEus}, {"abl", frStdR2}, {"iqU", frStdR2}, {"ier", frTailIer}, {"Ier", frTailIer},
	}
	frStdIteEndings = []frEnding{{"abil", frTailAbil}, {"ic", frTailIc}, {"iv", frStdR2}}
)

// frStdTail answers the stem once the ending of its table — the longest that ends it — is dealt with as it says.
func frStdTail(stem string, pv, p1, p2 int, table []frEnding) string {
	e, n := frMatch(stem, 0, table)
	if e == nil {
		return stem
	}
	cut := len(stem) - n
	switch e.kind {
	case frStdR2:
		if cut >= p2 {
			return stem[:cut]
		}
	case frTailAt:
		if cut >= p2 {
			s := stem[:cut]
			if strings.HasSuffix(s, "at") && len(s)-2 >= p2 {
				return s[:len(s)-2]
			}
			return s
		}
	case frTailEus:
		if cut >= p2 {
			return stem[:cut]
		}
		if cut >= p1 {
			return stem[:cut] + "eux"
		}
	case frTailIer:
		if cut >= pv {
			return stem[:cut] + "i"
		}
	case frTailAbil:
		if cut >= p2 {
			return stem[:cut]
		}
		return stem[:cut] + "abl"
	case frTailIc:
		if cut >= p2 {
			return stem[:cut]
		}
		return stem[:cut] + "iqU"
	}
	return stem
}

// frStdIc, frStdEmentTail, frStdIteTail and frStdIfTail are the tails of the endings that have one: what the
// definition tries after the ending is removed. frStdIfTail's at is tried first, and ic only after it went.
func frStdIc(stem string, p2 int) string {
	return frStdTail(stem, 0, 0, p2, []frEnding{{"ic", frTailIc}})
}

func frStdEmentTail(stem string, pv, p1, p2 int) string {
	return frStdTail(stem, pv, p1, p2, frStdEmentEndings)
}

func frStdIteTail(stem string, p2 int) string {
	return frStdTail(stem, 0, 0, p2, frStdIteEndings)
}

func frStdIfTail(stem string, p2 int) string {
	if strings.HasSuffix(stem, "at") && len(stem)-2 >= p2 {
		return frStdIc(stem[:len(stem)-2], p2)
	}
	return stem
}

// What the residual step does with an ending it matched in RV.
const (
	frResIon uint8 = iota // removed when it begins in R2 and s or t stands before it.
	frResIer              // i put for it.
	frResE                // removed.
)

// frResidualEndings are the endings of the residual step: the accents of ière are folded.
var frResidualEndings = []frEnding{
	{"ion", frResIon}, {"ier", frResIer}, {"iere", frResIer}, {"Ier", frResIer}, {"Iere", frResIer}, {"e", frResE},
}

// frResidualSuffix is the residual step, run when none of the three before it succeeded. A final s goes unless a,
// i, o, u or s keeps it — the definition keeps it after e grave too, and after an i that was a diaeresis; the
// fold has made the one an e, which would keep every plural in -es whole, and the other a plain i. Then, in RV,
// the longest of the endings. An ending whose condition fails changes nothing: the step is a try.
func frResidualSuffix(w string, pv, p2 int) string {
	if strings.HasSuffix(w, "s") && len(w) > 1 && strings.IndexByte("aious", w[len(w)-2]) < 0 {
		w = w[:len(w)-1]
	}
	e, n := frMatch(w, pv, frResidualEndings)
	if e == nil {
		return w
	}
	cut := len(w) - n
	switch e.kind {
	case frResIon:
		if cut >= p2 && cut > 0 && (w[cut-1] == 's' || w[cut-1] == 't') {
			return w[:cut]
		}
	case frResIer:
		return w[:cut] + "i"
	case frResE:
		return w[:cut]
	}
	return w
}

// frUnDouble removes the last letter of a double the definition names, or of eill.
func frUnDouble(w string) string {
	if len(w) > 3 && (strings.HasSuffix(w, "enn") || strings.HasSuffix(w, "onn") || strings.HasSuffix(w, "ett") ||
		strings.HasSuffix(w, "ell") || strings.HasSuffix(w, "eill")) {
		return w[:len(w)-1]
	}
	return w
}

// frLower is the postlude: the marks of the prelude are letters again. The accent the definition puts right
// before its last step — é and è for e — is nothing once the fold has run.
var frLower = strings.NewReplacer("I", "i", "U", "u", "Y", "y")
