package postgres

import (
	"strings"
	"unicode/utf8"
)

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
