// Package acronym reads the pairs of an acronym and its long form out of a
// document, and grows a query by them. No model is in it: the patterns are
// Schwartz–Hearst's — `Long Form (ACRO)` and `ACRO (Long Form)` — read by a
// scan over runes, so a letter of any script counts. Nothing here changes a
// search, a default or a tool.
package acronym

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The bounds. An acronym is two to six capital letters — `MCP`, `HTTP`,
// `R&D`, `B2B` —, dotted (`U.S.A.`) or plural (`APIs`) as a document or a
// query writes it; a long form has as many words at least as the acronym has
// letters and digits, and at most the lesser of twice as many and five more:
// its first word begins with the acronym's first letter and its last with the
// last, the letters between read in order off the initials of the words
// between, a word that begins with none of them passed over.
const (
	minLetters = 2
	maxLetters = 6
	// plusWords is how many words a long form may carry beyond the acronym's letters.
	plusWords = 5
	// quotes are trimmed off a word of the text before it is read: a quote
	// that opens or closes it, a bracket beside it.
	quotes = "«»\"'“”‘’[]()"
	// mostWordBytes is the longest word a long form may hold. A longer one is
	// no word of a long form and ends the words read back from a parenthesis,
	// so a text with no spaces at all is read once, not once a parenthesis.
	mostWordBytes = 128
)

// Pair is one acronym and its long form, as a document wrote them: the
// acronym as the table keys it — its letters and digits, lower case, no dot,
// hyphen or ampersand, no plural — and the long form as written, its spaces
// collapsed.
type Pair struct {
	Acronym  string
	LongForm string
}

// Normalize reads a token written as an acronym — two to six capital letters,
// digits, a dot, a hyphen or an ampersand between them, a plural `s` or
// `'s` after — and answers it as the table keys it, "" when the token is not
// written as one. A dot that ends the token is a sentence's, never the
// acronym's own: `U.S.A.` and `U.S.A` are one key.
func Normalize(token string) string {
	token = strings.Trim(token, ".")
	if plural, ok := strings.CutSuffix(token, "'s"); ok {
		token = plural
	} else if strings.HasSuffix(token, "s") && len(token) > 1 {
		token = strings.TrimSuffix(token, "s")
	}
	var b strings.Builder
	letters := 0
	for _, r := range token {
		switch {
		case unicode.IsUpper(r):
			letters++
			b.WriteRune(unicode.ToLower(r))
		case unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '.' || r == '-' || r == '&':
			// A separator inside the acronym: kept out of the key.
		default:
			return ""
		}
	}
	if letters < minLetters || letters > maxLetters {
		return ""
	}
	return b.String()
}

// Terms cuts the acronym-shaped tokens of a query, as the table keys them, in
// their order and once each: `USA` in `Where is the USA capital?`, `API` in
// `What are APIs?`, `U.S.A.` dotted. A capitalized word, a one-letter word and
// a token with a small letter inside are not acronyms.
func Terms(query string) []string {
	var out []string
	for w := range strings.FieldsSeq(query) {
		a := Normalize(tokenOf(w))
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// Expand grows a query by the long forms its acronym-shaped terms have in a
// table: a term the lookup knows is followed by its long form's words, the
// acronym itself kept — `What is an MCP?` with `mcp → Model Context Protocol`
// is asked as `What is an MCP? Model Context Protocol`. A term the table does
// not know changes nothing; with no term known, the query is answered as it
// came and false.
func Expand(query string, lookup func(acronym string) ([]string, bool)) (string, bool) {
	var added []string
	found := false
	for _, a := range Terms(query) {
		long, ok := lookup(a)
		if !ok {
			continue
		}
		found = true
		for _, l := range long {
			for w := range strings.FieldsSeq(l) {
				if x := tokenOf(w); x != "" && !slices.Contains(added, x) {
					added = append(added, x)
				}
			}
		}
	}
	if !found {
		return query, false
	}
	return strings.TrimSpace(query) + " " + strings.Join(added, " "), true
}

// Pairs reads a text as a document wrote it and answers every pair its two
// patterns hold, in the text's order, once each: `Long Form (ACRO)` and
// `ACRO (Long Form)`, the long form as the words before or inside the
// parentheses. A parenthesis inside a parenthesis, a content with a sign that
// is no letter's, and a long form whose initials do not spell the acronym
// give nothing.
func Pairs(text string) []Pair {
	var out []Pair
	seen := map[string]struct{}{}
	add := func(a, l string) {
		k := a + "\x1f" + l
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		out = append(out, Pair{Acronym: a, LongForm: l})
	}
	for i, r := range text {
		if r != '(' {
			continue
		}
		// The parenthesis ends at the next bracket of either kind: a `(` first is a parenthesis inside one, passed
		// by — its turn comes next — and the text from here to that bracket is the content, read once.
		j := strings.IndexAny(text[i+1:], "()")
		if j < 0 {
			break
		}
		if text[i+1+j] == '(' {
			continue
		}
		inside := strings.TrimSpace(text[i+1 : i+1+j])
		// `ACRO (Long Form)`: the words inside spell the acronym before the parenthesis.
		if long, ok := longForm(inside); ok {
			if a := Normalize(tokenBefore(text[:i])); a != "" && spells(a, long) {
				add(a, strings.Join(long, " "))
			}
		}
		// `Long Form (ACRO)`: the parenthesis holds the acronym, the words before it the long form.
		if a := Normalize(inside); a != "" {
			for _, window := range windowsBefore(text[:i], maxWindow(a)) {
				if spells(a, window) {
					add(a, strings.Join(window, " "))
					break
				}
			}
		}
	}
	return out
}

// longForm reads a parenthesis's content as the words of a long form: letters,
// digits, spaces, hyphens, apostrophes and ampersands alone; two words at the
// least, since an acronym has two letters.
func longForm(inside string) ([]string, bool) {
	if inside == "" || strings.ContainsFunc(inside, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsSpace(r) && !wordRune(r)
	}) {
		return nil, false
	}
	words := wordsOf(inside)
	return words, len(words) >= minLetters
}

// wordRune says whether a rune stands inside a word of a long form: a hyphen,
// an apostrophe or an ampersand.
func wordRune(r rune) bool { return r == '-' || r == '\'' || r == '&' }

// wordsOf is a text's words apart by spaces, quotes and brackets trimmed off each.
func wordsOf(s string) []string {
	var out []string
	for w := range strings.FieldsSeq(s) {
		out = append(out, strings.Trim(w, quotes))
	}
	return out
}

// tokenBefore is the last token before an opening parenthesis, quotes and
// brackets trimmed. It reads the end of the text alone, never what stands
// before the last word: a document is asked this once a parenthesis.
func tokenBefore(before string) string {
	last := lastWords(before, 1)
	if len(last) == 0 {
		return ""
	}
	return last[0]
}

// windowsBefore is the candidates for a long form before an opening
// parenthesis: the words that end at it, shortest first — minLetters words,
// then one more, up to most — each word a letter's, a digit's, a hyphen's, an
// apostrophe's or an ampersand's, never a comma or a full stop; a word that is
// none ends every window at it, so the longest come to an end there. The
// words are read back from the parenthesis as far as most reaches, and no
// further than a word longer than mostWordBytes: the cost of a parenthesis is
// its own, not the document's, so a text of many asks is read in one pass and
// not once a parenthesis.
func windowsBefore(before string, most int) [][]string {
	all := lastWords(before, most)
	var windows [][]string
	for k := minLetters; k <= min(len(all), most); k++ {
		w := all[len(all)-k:]
		if !longWords(w) {
			break
		}
		windows = append(windows, w)
	}
	return windows
}

// lastWords is the last n words of a text, in its order and as wordsOf reads
// them — apart by spaces, quotes and brackets trimmed off each — read back
// from its end and no further than the n-th word — nor past a word longer than
// mostWordBytes, which is no word of a long form: nothing before it stands
// next to a parenthesis, so the words answered are those after it alone.
func lastWords(s string, n int) []string {
	out := make([]string, 0, min(n, 4))
	end := len(s)
	for len(out) < n && end > 0 {
		for end > 0 {
			r, size := utf8.DecodeLastRuneInString(s[:end])
			if !unicode.IsSpace(r) {
				break
			}
			end -= size
		}
		if end == 0 {
			break
		}
		stop := end
		for stop > 0 && end-stop <= mostWordBytes {
			r, size := utf8.DecodeLastRuneInString(s[:stop])
			if unicode.IsSpace(r) {
				break
			}
			stop -= size
		}
		if end-stop > mostWordBytes {
			break
		}
		out = append(out, strings.Trim(s[stop:end], quotes))
		end = stop
	}
	slices.Reverse(out)
	return out
}

// longWords says whether every word may stand in a long form: a letter's, a
// digit's, a hyphen's, an apostrophe's or an ampersand's, and not empty.
func longWords(words []string) bool {
	return !slices.ContainsFunc(words, func(w string) bool {
		return w == "" || strings.ContainsFunc(w, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !wordRune(r)
		})
	})
}

// maxWindow is the most words a long form of an acronym has: the lesser of
// twice its letters and digits and five more than them.
func maxWindow(acronym string) int {
	n := utf8.RuneCountInString(acronym)
	return min(2*n, n+plusWords)
}

// spells says whether the words are the long form of an acronym: as many words
// at least as the acronym has letters and digits, at most maxWindow; the
// first word begins with the acronym's first, the last with its last, and the
// letters between are read in order off the initials of the words between,
// a word that begins with none of them passed over.
func spells(acronym string, words []string) bool {
	a := []rune(acronym)
	if len(words) < len(a) || len(words) > maxWindow(acronym) {
		return false
	}
	first := make([]rune, len(words))
	for i, w := range words {
		r, _ := utf8.DecodeRuneInString(w)
		if first[i] = initial(r); first[i] == 0 {
			return false
		}
	}
	if first[0] != a[0] || first[len(first)-1] != a[len(a)-1] {
		return false
	}
	// The letters between, a subsequence of the initials between.
	j := 0
	for _, w := range first[1 : len(first)-1] {
		if j < len(a)-2 && w == a[1+j] {
			j++
		}
	}
	return j == len(a)-2
}

// initial is a rune as the key of an initial: a letter lower cased, a digit
// as it is, nothing else.
func initial(r rune) rune {
	switch {
	case unicode.IsLetter(r):
		return unicode.ToLower(r)
	case unicode.IsDigit(r):
		return r
	}
	return 0
}

// tokenOf is a word's token for the table's key: from its first letter or
// digit until a sign that is no acronym's — a bracket, a question mark, a
// slash — ends it.
func tokenOf(w string) string {
	w = strings.Trim(w, quotes)
	end := len(w)
	for i, r := range w {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '-' && r != '&' && r != '\'' {
			end = i
			break
		}
	}
	return w[:end]
}
