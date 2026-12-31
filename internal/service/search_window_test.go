package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// windowFill is n words of filler, six characters each.
func windowFill(n int) string { return strings.Repeat("слово ", n) }

// The snippet of a hit the word leg matched is the window around the densest run of the query's terms: the run of
// three is chosen over a lone term, the window is centred on it, a word is left whole at each edge, an ellipsis stands
// at each cut and the whole is within the bound.
func TestWindowIsCentredOnTheDensestRun(t *testing.T) {
	terms := termsOf("needle здесь")
	// A lone term on a line, a line of 480 characters of filler, the run of three on its line, 480 more: the lines
	// join as the snippet reads them, the window of 198 is centred on the run, opens at a word's start and ends
	// before the last cut word.
	// run is the densest run: two of the query's terms side by side, then the third.
	run := "needle " + "needle здесь"
	text := "needle\n" + windowFill(80) + run + "\n" + windowFill(80)
	got := windowOf(text, terms)
	want := "…" + strings.Repeat("слово ", 15) + run + "\n" + strings.Repeat("слово ", 13) + "слово…"
	assert.Equal(t, want, got)
	assert.Equal(t, 2, strings.Count(got, "needle"), "the lone term before the run is not in the window")
	assert.LessOrEqual(t, utf8.RuneCountInString(got), SnippetMaxRunes, "never over the bound")
	assert.True(t, utf8.ValidString(got), "never a character in two")
}

// A text that fits the bound is answered whole; one that holds the term in either case finds it; one of no term of
// the query keeps the head, as the snippet of a hit the vectors placed alone does.
func TestWindowOfShortTextsAndOfNoTerm(t *testing.T) {
	terms := termsOf("needle")
	for _, tc := range []struct{ name, text, want string }{
		{"a short text, whole", "one needle two\n", "one needle two"},
		{"a term in either case", "The NEEDLE is here.\n", "The NEEDLE is here."},
		{"a term is a run of letters and digits: a longer word is not it", "memoryList is one identifier.\n", ""},
		{"a text at the bound, whole", strings.Repeat("ж", 120) + " needle " + strings.Repeat("ж", 71), strings.Repeat("ж", 120) + " needle " + strings.Repeat("ж", 71)},
		{"no term: the head", "Short head.\nThe second line.\nThird.\n", "Short head.\nThe second line."},
		{"an empty chunk gives no key", "  \n\n\t\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want == "" && tc.name != "an empty chunk gives no key" {
				// A longer word is no term: the head answers, as the empty run's rule says.
				assert.Equal(t, snippetOf(tc.text, termsOf("needle")), windowOf(tc.text, termsOf("needle")))
				return
			}
			assert.Equal(t, tc.want, windowOf(tc.text, terms))
		})
	}
	// A text one character over the bound is a window: an ellipsis at each cut, the term inside.
	text := strings.Repeat("ж", 120) + " needle " + strings.Repeat("ж", 73)
	got := windowOf(text, terms)
	assert.Equal(t, "…needle "+strings.Repeat("ж", 73), got)
	assert.LessOrEqual(t, utf8.RuneCountInString(got), SnippetMaxRunes)
}

// The window never cuts a character in two, never steps over the bound, and leaves no word in two at an edge: a
// multi-byte script of long words around the term, a term at each end, a text far over the bound.
func TestWindowKeepsTheBudgetAndTheRunes(t *testing.T) {
	terms := termsOf("needle")
	for _, tc := range []struct{ name, text string }{
		{"long words of one script around the term", strings.Repeat("ж", 300) + " needle " + strings.Repeat("ж", 300)},
		{"a term at each end, the filler between", "needle " + strings.Repeat("слово ", 100) + "needle"},
		{"a term at the start", "needle " + strings.Repeat("слово ", 100)},
		{"a term at the end", strings.Repeat("слово ", 100) + "needle"},
		{"a term beside punctuation", strings.Repeat("слово ", 100) + "(needle), and " + strings.Repeat("слово ", 100)},
		{"a term after a line's end", strings.Repeat("слово ", 100) + "\nneedle\n" + strings.Repeat("слово ", 100)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := windowOf(tc.text, terms)
			assert.True(t, utf8.ValidString(got), "never a character in two")
			assert.LessOrEqual(t, utf8.RuneCountInString(got), SnippetMaxRunes, "never over the bound")
			assert.Contains(t, got, "needle", "the term the words matched is in the window")
			// The cut words are left out: the text holds the window's body as it stands.
			body := strings.Trim(got, ellipsis)
			assert.Contains(t, strings.Join(snippetLines(tc.text), "\n"), body)
			assert.NotEqual(t, "", body, "the body is never empty")
			if strings.HasPrefix(got, ellipsis) {
				assert.NotEqual(t, " ", body[:1], "no space after the ellipsis")
			}
			if strings.HasSuffix(got, ellipsis) {
				assert.NotEqual(t, " ", body[len(body)-1:], "no space before the ellipsis")
			}
		})
	}
}

// A search answers the window for the hits the words matched — every hit of the word mode, and of the hybrid, where
// the words place a hit beside the vectors — and the head for a hit of the vector mode alone.
func TestASearchAnswersTheWindowForTheHitsTheWordsMatched(t *testing.T) {
	svc := listingService(t, teststore.Store(t))
	seedListing(t, svc)
	reader := token(t, svc, store.ScopeRead)
	terms := termsOf(listingQuery)
	for _, mode := range []string{ModeWord, modeHybrid} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: listingQuery, Bundle: "kb", Mode: mode})
		require.NoError(t, err)
		require.Len(t, res.Hits, 3, mode)
		for _, h := range res.Hits {
			assert.Equal(t, windowOf(h.Text, terms), h.Snippet, "%s in %s: the window of a hit the words matched", h.Path, mode)
			assert.Contains(t, h.Snippet, listingQuery)
		}
	}
	res, err := svc.Search(t.Context(), reader, &Query{Text: listingQuery, Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	require.Len(t, res.Hits, 3)
	for _, h := range res.Hits {
		assert.Equal(t, snippetOf(h.Text, terms), h.Snippet, "%s: a hit of the vectors alone keeps the head", h.Path)
	}
}

// The chunk the words matched is answered by its window through several databases too: the union carries the words'
// hits of every database.
func TestWordMatchedOfAState(t *testing.T) {
	a, b, c := store.Hit{ConceptID: 1}, store.Hit{ConceptID: 2}, store.Hit{ConceptID: 3}
	st := searchState{hits: []store.Hit{a, b, c}, words: []store.Hit{a, c}}
	matched := wordMatched(&st)
	_, isA := matched[keyOf(&a)]
	_, isC := matched[keyOf(&c)]
	_, isB := matched[keyOf(&b)]
	assert.True(t, isA && isC, "a and c: the words placed them")
	assert.False(t, isB, "b: placed by the vectors alone")
	assert.Nil(t, wordMatched(&searchState{}), "no words: nobody is matched")
}
