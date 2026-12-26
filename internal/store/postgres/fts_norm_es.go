package postgres

import "strings"

// The Spanish stemmer of the normalised words: the published Snowball Spanish algorithm — its regions and its
// steps in their order — written by hand from its definition
// (https://snowballstem.org/algorithms/spanish/stemmer.html and the language's snowball source, looked up on
// 2026-12-25), as the English one (stemEN) and the Russian one (stemRU) were. It runs on the letters a to z alone,
// lower case: the normaliser folds a Spanish word's diacritics before the word comes here, on the index's side and
// on the query's alike, so an accented word and the same typed without its accents give one stem. A suffix the
// definition spells with an accent stands here in its folded form, and beside it the form it takes when the accent
// was never typed (ía and ia): after the fold the two are one. The closing pass that removes the accents is
// nothing here.

// stemES reduces a Spanish word — lower case, a to z — to the stem its inflections share, as the published Snowball
// Spanish stemmer does: bibliotecas and biblioteca give bibliotec. The regions are marked on the whole word first:
// RV, and R1 and R2 as the English stemmer's. A suffix goes where its step says — in RV, in R1, in R2 — and the
// steps run once each: a standard suffix cut leaves the verb's alone.
func stemES(w string) string {
	pv, p1, p2 := esRegions(w)
	w = esAttachedPronoun(w, pv)
	s, done := esStandardSuffix(w, p1, p2)
	if !done {
		if s, done = esYSuffix(w, pv); !done {
			s, _ = esVerbSuffix(w, pv)
		}
	}
	return esResidual(s, pv)
}

// esVowel reports whether a byte is a vowel of the stemmer: a, e, i, o, u.
func esVowel(c byte) bool { return strings.IndexByte("aeiou", c) >= 0 }

// esNext is the index of the first vowel of w at or after from, or of the first consonant when vowel is false;
// -1 when there is none.
func esNext(w string, from int, vowel bool) int {
	for i := from; i < len(w); i++ {
		if esVowel(w[i]) == vowel {
			return i
		}
	}
	return -1
}

// esRegions is where the word's regions begin, as byte positions: RV, R1 and R2. A region that never begins is
// the end of the word. RV is after the next vowel when the second letter is a consonant, after the next
// consonant when the word begins with two vowels, and after the third letter when it begins consonant-vowel.
// R1 begins after the first consonant that follows a vowel, and R2 the same way after R1.
func esRegions(w string) (pv, p1, p2 int) {
	n := len(w)
	pv, p1, p2 = n, n, n
	if n > 1 {
		switch {
		case !esVowel(w[1]):
			if i := esNext(w, 2, true); i >= 0 {
				pv = i + 1
			}
		case esVowel(w[0]):
			if i := esNext(w, 2, false); i >= 0 {
				pv = i + 1
			}
		default:
			pv = min(3, n)
		}
	}
	if i := esNext(w, 0, true); i >= 0 {
		if j := esNext(w, i+1, false); j >= 0 {
			p1 = j + 1
			if k := esNext(w, p1, true); k >= 0 {
				if l := esNext(w, k+1, false); l >= 0 {
					p2 = l + 1
				}
			}
		}
	}
	return pv, p1, p2
}

// esLongest is the size of the longest of a step's suffixes that the word ends with; 0 when none fits. The
// longest alone is tried, as the definition's among does: its condition failing fails the step, and a shorter
// suffix is not tried in its place.
func esLongest(w string, list []string) int {
	n := 0
	for _, s := range list {
		if len(s) > n && strings.HasSuffix(w, s) {
			n = len(s)
		}
	}
	return n
}

// esCut takes the longest of a step's suffixes off the word when it lies whole in the region that begins at
// from. The answer says whether anything was cut.
func esCut(w string, from int, list []string) (string, bool) {
	n := esLongest(w, list)
	if n == 0 || len(w)-n < from {
		return w, false
	}
	return w[:len(w)-n], true
}

// esAttachedPronoun takes a pronoun off the end of a verb form: sela selo … la le lo — when the form that
// precedes it lies in RV, as iendo, ando, ar, er or ir do, or yendo. An accented form (iéndo, ándo, ár, ér, ír)
// is its accentless one after the fold, so the pronoun goes and the form stands. A yendo gives what the step of
// the verbs in y gives (esCutAfterU): the definition's ('u' delete) — the u is the test before the suffix, and the
// suffix goes, nothing in its place. A yendo with no u before it stays, with its pronoun. A pronoun after
// anything else stays.
func esAttachedPronoun(w string, pv int) string {
	n := esLongest(w, esPronouns)
	if n == 0 {
		return w
	}
	head := w[:len(w)-n]
	m := esLongest(head, esVerbForms)
	if m == 0 || len(head)-m < pv {
		return w
	}
	if head[len(head)-m:] == "yendo" {
		if s, ok := esCutAfterU(head, pv, esVerbForms); ok {
			return s
		}
		return w
	}
	return head
}

var (
	esPronouns  = []string{"me", "se", "sela", "selo", "selas", "selos", "la", "le", "lo", "las", "les", "los", "nos"}
	esVerbForms = []string{"iendo", "ando", "ar", "er", "ir", "yendo"}
)

// esRule is one suffix of the standard step: what takes its place, and its kind — 0: cut in R2; 1: cut in R2,
// then ic in R2; 2: replaced in R2; 3: amente, cut in R1, then iv — with at before it — os, ic or ad in R2;
// 4: mente, cut in R2, then ante, able or ible in R2; 5: idad, cut in R2, then abil, ic or iv in R2; 6: iva,
// cut in R2, then at in R2.
type esRule struct {
	suffix, by string
	kind       uint8
}

var esStandard = []esRule{
	{"anza", "", 0}, {"anzas", "", 0}, {"ico", "", 0}, {"ica", "", 0}, {"icos", "", 0}, {"icas", "", 0},
	{"ismo", "", 0}, {"ismos", "", 0}, {"able", "", 0}, {"ables", "", 0}, {"ible", "", 0}, {"ibles", "", 0},
	{"ista", "", 0}, {"istas", "", 0}, {"oso", "", 0}, {"osa", "", 0}, {"osos", "", 0}, {"osas", "", 0},
	{"amiento", "", 0}, {"amientos", "", 0}, {"imiento", "", 0}, {"imientos", "", 0},
	{"adora", "", 1}, {"ador", "", 1}, {"acion", "", 1}, {"adoras", "", 1}, {"adores", "", 1}, {"aciones", "", 1},
	{"ante", "", 1}, {"antes", "", 1}, {"ancia", "", 1}, {"ancias", "", 1},
	{"logia", "log", 2}, {"logias", "log", 2}, {"ucion", "u", 2}, {"uciones", "u", 2},
	{"encia", "ente", 2}, {"encias", "ente", 2},
	{"amente", "", 3}, {"mente", "", 4}, {"idad", "", 5}, {"idades", "", 5},
	{"iva", "", 6}, {"ivo", "", 6}, {"ivas", "", 6}, {"ivos", "", 6},
}

var (
	esIC      = []string{"ic"}
	esAfterIv = []string{"iv", "os", "ic", "ad"}
	esAfterM  = []string{"ante", "able", "ible"}
	esAfterD  = []string{"abil", "ic", "iv"}
	esAt      = []string{"at"}
)

// esStandardSuffix cuts the standard step's longest suffix when its region holds it, and what its kind cuts
// after it. The answer says whether a suffix went: then the two steps of the verbs are not run.
func esStandardSuffix(w string, p1, p2 int) (string, bool) {
	best := esRule{}
	for _, r := range esStandard {
		if len(r.suffix) > len(best.suffix) && strings.HasSuffix(w, r.suffix) {
			best = r
		}
	}
	if best.suffix == "" {
		return w, false
	}
	from := p2
	if best.kind == 3 {
		from = p1
	}
	if len(w)-len(best.suffix) < from {
		return w, false
	}
	s := w[:len(w)-len(best.suffix)] + best.by
	switch best.kind {
	case 1:
		s, _ = esCut(s, p2, esIC)
	case 3:
		if n := esLongest(s, esAfterIv); n > 0 && len(s)-n >= p2 {
			if s[len(s)-n:] == "iv" && strings.HasSuffix(s[:len(s)-n], "at") && len(s)-n-2 >= p2 {
				n += 2
			}
			s = s[:len(s)-n]
		}
	case 4:
		s, _ = esCut(s, p2, esAfterM)
	case 5:
		s, _ = esCut(s, p2, esAfterD)
	case 6:
		s, _ = esCut(s, p2, esAt)
	}
	return s, true
}

var esYSuffixes = []string{"ya", "ye", "yan", "yen", "yeron", "yendo", "yo", "yas", "yes", "yais", "yamos"}

// esCutAfterU takes the longest of a step's suffixes off the word when it lies whole in the region that begins at
// from and a u stands before it, and puts nothing in its place — the definition's ('u' delete): the u is the test
// before the suffix. The answer says whether anything was cut.
func esCutAfterU(w string, from int, list []string) (string, bool) {
	n := esLongest(w, list)
	if n == 0 || len(w)-n < from || !strings.HasSuffix(w[:len(w)-n], "u") {
		return w, false
	}
	return w[:len(w)-n], true
}

// esYSuffix takes a verb's suffix in y off in RV where a u stands before it, and puts nothing in its place, as the
// definition does: ya, yendo, yo — yó once folded — and their forms give the verb's u alone. A y with no u before
// it stays, and the verb's suffixes are tried.
func esYSuffix(w string, pv int) (string, bool) { return esCutAfterU(w, pv, esYSuffixes) }

var (
	esGuVerbs = []string{"en", "es", "eis", "emos"}
	esVerbs   = []string{
		"arian", "arias", "aran", "aras", "ariais", "aria", "areis", "ariamos", "aremos", "ara", "are",
		"erian", "erias", "eran", "eras", "eriais", "eria", "ereis", "eriamos", "eremos", "era", "ere",
		"irian", "irias", "iran", "iras", "iriais", "iria", "ireis", "iriamos", "iremos", "ira", "ire",
		"aba", "ada", "ida", "ia", "ara", "iera", "ad", "ed", "id", "ase", "iese", "aste", "iste", "an",
		"aban", "ian", "aran", "ieran", "asen", "iesen", "aron", "ieron", "ado", "ido", "ando", "iendo",
		"io", "ar", "er", "ir", "as", "abas", "adas", "idas", "ias", "aras", "ieras", "ases", "ieses",
		"is", "ais", "abais", "iais", "arais", "ierais", "aseis", "ieseis", "asteis", "isteis", "ados",
		"idos", "amos", "abamos", "iamos", "imos", "aramos", "ieramos", "iesemos", "asemos",
	}
)

// esVerbSuffix takes a verb's suffix off in RV: en, es, éis — eis once folded — and emos, with the u of a gu
// before them, the gu outside RV allowed; and every other ending of the definition's list.
func esVerbSuffix(w string, pv int) (string, bool) {
	n := esLongest(w, esVerbs)
	if g := esLongest(w, esGuVerbs); g > n && len(w)-g >= pv {
		cut := g
		if strings.HasSuffix(w[:len(w)-g], "gu") {
			cut++
		}
		return w[:len(w)-cut], true
	}
	if n == 0 || len(w)-n >= pv {
		return esCut(w, pv, esVerbs)
	}
	return w, false
}

var esResiduals = []string{"os", "a", "o", "i"}

// esResidual takes the last suffix off in RV: os, a, o — and í, once folded i — or e — é once folded — with
// the u of a gu before it when that u lies in RV.
func esResidual(w string, pv int) string {
	if s, ok := esCut(w, pv, esResiduals); ok {
		return s
	}
	if s, ok := esCut(w, pv, []string{"e"}); ok {
		if strings.HasSuffix(s, "gu") && len(s) > pv {
			s = s[:len(s)-1]
		}
		return s
	}
	return w
}
