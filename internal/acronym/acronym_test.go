package acronym

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalize(t *testing.T) {
	cases := []struct {
		name, token, key string
	}{
		{"capitals", "MCP", "mcp"},
		{"a digit", "B2B", "b2b"},
		{"an ampersand", "R&D", "rd"},
		{"dotted", "U.S.A.", "usa"},
		{"a sentence's dot", "USA.", "usa"},
		{"plural", "APIs", "api"},
		{"plural apart", "API's", "api"},
		{"a hyphen", "X-RAY", "xray"},
		{"Cyrillic", "НАТО", "нато"},
		{"two", "OK", "ok"},
		{"six", "ARPANET", ""}, // seven letters
		{"one letter", "I", ""},
		{"a capitalized word", "The", ""},
		{"a small letter inside", "IPv6", ""},
		{"a word", "JavaScript", ""},
		{"digits", "2024", ""},
		{"empty", "", ""},
		{"a sign", "I/O", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.key, Normalize(c.token))
		})
	}
}

func TestPairs(t *testing.T) {
	cases := []struct {
		name, text string
		want       []Pair
	}{
		{"long form then acronym", "The Model Context Protocol (MCP) is a standard.",
			[]Pair{{"mcp", "Model Context Protocol"}}},
		{"acronym then long form", "MCP (Model Context Protocol) is a standard.",
			[]Pair{{"mcp", "Model Context Protocol"}}},
		{"function words passed over", "the United States of America (USA)",
			[]Pair{{"usa", "United States of America"}}},
		{"the words before are left out", "set up by the World Health Organization (WHO)",
			[]Pair{{"who", "World Health Organization"}}},
		{"a full stop ends the window", "It was founded in 1948. The World Health Organization (WHO) acts.",
			[]Pair{{"who", "World Health Organization"}}},
		{"Cyrillic", "Содружество Независимых Государств (СНГ)",
			[]Pair{{"снг", "Содружество Независимых Государств"}}},
		{"plural acronym", "Personal computers (PCs) are everywhere.",
			[]Pair{{"pc", "Personal computers"}}},
		{"dotted acronym", "U.S.A. (United States of America)",
			[]Pair{{"usa", "United States of America"}}},
		{"a parenthesis inside", "MCP (Model Context Protocol (MCP))",
			[]Pair{{"mcp", "Model Context Protocol"}}},
		{"twice, once", "MCP (Model Context Protocol). The Model Context Protocol (MCP) again.",
			[]Pair{{"mcp", "Model Context Protocol"}}},
		{"two pairs", "WHO (World Health Organization) and MCP (Model Context Protocol)",
			[]Pair{{"who", "World Health Organization"}, {"mcp", "Model Context Protocol"}}},
		// The bounds on the long form's length.
		{"under: fewer words than letters", "The World Health (WHO)", nil},
		{"over: more words than twice the letters", "Alpha Beta Charlie Delta echo foxtrot golf hotel (ABCD)", nil},
		{"at twice the letters", "Alpha Beta of Charlie and Delta (ABCD)",
			[]Pair{{"abcd", "Alpha Beta of Charlie and Delta"}}},
		// The capitals.
		{"initials out of order", "Health World Organization (WHO)", nil},
		{"the last letter unmatched", "World Health Assembly (WHO)", nil},
		{"an acronym of one letter", "a (b)", nil},
		{"a word of the text", "See the README (docs) for more.", nil},
		{"a content with a comma", "MCP (Model Context Protocol, 2023)", nil},
		{"no parenthesis", "The Model Context Protocol, MCP, is a standard.", nil},
		{"empty", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, Pairs(c.text))
		})
	}
}

// A long text is read in one pass: the words before a parenthesis are read back from it as far as the longest window
// reaches, never the whole text again — a document of many pairs finds every one, the last among them.
func TestPairsOfALongText(t *testing.T) {
	words := []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot"}
	var text strings.Builder
	var want []Pair
	for range 200 {
		for _, x := range words {
			for j, y := range words {
				z := words[(j+1)%len(words)]
				long := x + " " + y + " " + z
				a := strings.ToLower(string(x[0]) + string(y[0]) + string(z[0]))
				text.WriteString(long + " (" + strings.ToUpper(a) + "). ")
				if p := (Pair{Acronym: a, LongForm: long}); !slices.Contains(want, p) {
					want = append(want, p)
				}
			}
		}
	}
	require.Len(t, want, 36)
	got := Pairs(text.String())
	assert.Equal(t, want, got)
	assert.Equal(t, want, Pairs(strings.Repeat("A line of plain words, with no parenthesis at all. ", 5000)+text.String()),
		"what stands before the pairs is not read again for each")
}

// A text with no spaces at all is read in one pass: a word is read back no further than mostWordBytes, and a
// parenthesis ends at the next bracket. The bodies are of a size the text before each parenthesis cannot be read
// again for — the run's own alarm stands over a return to that.
func TestPairsOfATextWithNoSpaces(t *testing.T) {
	const n = 1 << 20
	mcp := Pair{Acronym: "mcp", LongForm: "Model Context Protocol"}
	assert.Empty(t, Pairs(strings.Repeat("(AB)", n)), "a parenthesis a token: no word spells anything")
	assert.Empty(t, Pairs(strings.Repeat("(", n)+")"), "a parenthesis inside a parenthesis is passed by, each once")
	assert.Empty(t, Pairs(strings.Repeat("(", n)+strings.Repeat("AB ", n)+")"), "a content in no parenthesis")
	assert.Empty(t, Pairs(strings.Repeat("A", n)+" (MCP)"), "a word longer than a long form's is no word of one")
	assert.Equal(t, []Pair{mcp}, Pairs(strings.Repeat("A", n)+" Model Context Protocol (MCP)"),
		"the words after a long word are read as they stand")
	assert.Equal(t, []Pair{mcp}, Pairs(strings.Repeat("(", n)+strings.Repeat("A", n)+" Model Context Protocol (MCP) (Model Context Protocol)"),
		"the same, inside a parenthesis of many")
}

func TestTerms(t *testing.T) {
	cases := []struct {
		name, query string
		want        []string
	}{
		{"one", "Where is the USA capital?", []string{"usa"}},
		{"plural", "What are APIs?", []string{"api"}},
		{"dotted", "u.s.a. is not asked", nil}, // small letters: not an acronym
		{"two", "U.S.A. and NATO", []string{"usa", "nato"}},
		{"once each", "The USA and the USA", []string{"usa"}},
		{"in brackets", "how does (MCP) work", []string{"mcp"}},
		{"a capitalized word", "How do I use The Thing?", nil},
		{"empty", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, Terms(c.query))
		})
	}
}

func TestExpand(t *testing.T) {
	table := map[string][]string{"mcp": {"Model Context Protocol"}, "pc": {"personal computers"}}
	lookup := func(a string) ([]string, bool) {
		l, ok := table[a]
		return l, ok
	}
	t.Run("a known acronym", func(t *testing.T) {
		got, found := Expand("What is an MCP?", lookup)
		require.True(t, found)
		assert.Equal(t, "What is an MCP? Model Context Protocol", got)
	})
	t.Run("an unknown one changes nothing", func(t *testing.T) {
		got, found := Expand("What is XYZ?", lookup)
		assert.False(t, found)
		assert.Equal(t, "What is XYZ?", got)
	})
	t.Run("no acronym", func(t *testing.T) {
		_, found := Expand("What is a protocol?", lookup)
		assert.False(t, found)
	})
	t.Run("one of two known", func(t *testing.T) {
		got, found := Expand("MCP or XYZ", lookup)
		require.True(t, found)
		assert.Equal(t, "MCP or XYZ Model Context Protocol", got)
	})
	t.Run("two, in the order of the query", func(t *testing.T) {
		got, found := Expand("PCs and the MCP", lookup)
		require.True(t, found)
		assert.Equal(t, "PCs and the MCP personal computers Model Context Protocol", got)
	})
}
