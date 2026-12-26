package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pageKinds is the count SECURITY.md gives the kinds of the change feed; pageFamilies is a count
// by family, the name of a family of the page beside.
var (
	pageKinds    = regexp.MustCompile(`for ([a-z-]+) kinds of change`)
	pageFamilies = []struct{ page, family string }{
		{"concept", "concept"}, {"task", "task"}, {"bundle", "bundle"}, {"connection", "connection"},
		{"file or an asset", "file|asset"}, {"skill", "skill"}, {"plugin", "plugin"},
	}
)

// words prints a number as a page does, in words up to ninety-nine.
func words(n int) string {
	units := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
	teens := []string{"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens := []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	switch {
	case n < 10:
		return units[n]
	case n < 20:
		return teens[n-10]
	case n < 100:
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + "-" + units[n%10]
	}
	return strconv.Itoa(n)
}

// numberOf reads a number a page prints, as a word or as digits.
func numberOf(t *testing.T, said string) int {
	t.Helper()
	for n := range 100 {
		if words(n) == said {
			return n
		}
	}
	n, err := strconv.Atoi(said)
	require.NoError(t, err, "%q is not a number as a page prints it", said)
	return n
}

// feedBullet is the bullet of SECURITY.md on what the change feed carries, its lines joined.
func feedBullet(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "SECURITY.md"))
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(raw), "- **The feed carries identifiers, never content**:")
	require.True(t, found, "SECURITY.md: the bullet on what the feed carries")
	bullet, _, _ := strings.Cut(rest, "\n- ")
	return strings.Join(strings.Fields(bullet), " ")
}

// SECURITY.md counts the kinds of the change feed as ChangeKinds holds them, in all and by
// family: a kind that comes, or another number in the page, is red here. Files alone: no server,
// no configuration.
func TestSecurityPageCountsTheKindsOfTheFeed(t *testing.T) {
	kinds := ChangeKinds()
	byFamily := map[string]int{}
	for _, kind := range kinds {
		family, _, _ := strings.Cut(kind, ".")
		byFamily[family]++
	}

	bullet := feedBullet(t)
	m := pageKinds.FindStringSubmatch(bullet)
	require.NotNil(t, m, "SECURITY.md: the count of the kinds of the feed")
	require.Equal(t, len(kinds), numberOf(t, m[1]), "SECURITY.md counts the kinds of the feed as ChangeKinds holds them")

	counted := 0
	for _, f := range pageFamilies {
		held := 0
		for family := range strings.SplitSeq(f.family, "|") {
			held += byFamily[family]
		}
		require.NotZero(t, held, "no kind of the feed is of %s", f.family)
		said := regexp.MustCompile(`([a-z-]+) of a ` + f.page + `\b`).FindStringSubmatch(bullet)
		require.NotNil(t, said, "SECURITY.md: the count of the kinds of %s", f.page)
		require.Equal(t, held, numberOf(t, said[1]), "SECURITY.md counts the kinds of the feed of %s", f.page)
		counted += held
	}
	require.Equal(t, len(kinds), counted, "every family of ChangeKinds is named in SECURITY.md: %v", byFamily)
}
