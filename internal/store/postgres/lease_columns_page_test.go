package postgres

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var (
	// createConcepts is the table of concepts as a migration declares it: the block ends at a
	// bracket that opens a line.
	createConcepts = regexp.MustCompile(`(?s)CREATE TABLE (?:IF NOT EXISTS )?concepts\s*\((.*?)\n\)`)
	// columnOfTable is a column of that block that begins with lease_.
	columnOfTable = regexp.MustCompile(`(?m)^\s+(lease_[a-z_]+)\s+\w`)
	columnAdded   = regexp.MustCompile(`ALTER TABLE concepts\s+ADD COLUMN (?:IF EXISTS )?(lease_[a-z_]+)`)
	columnDropped = regexp.MustCompile(`ALTER TABLE concepts\s+DROP COLUMN (?:IF EXISTS )?(lease_[a-z_]+)`)
	// pageLeaseCount is the count SECURITY.md gives the lease columns.
	pageLeaseCount = regexp.MustCompile(`the ([a-z-]+) lease columns`)
)

// declaredLeaseColumns answers, in the order the migrations declare them, the columns of concepts that
// begin with lease_: the table's own, then what a later file added, less what one dropped.
func declaredLeaseColumns(t *testing.T) []string {
	t.Helper()
	schema, err := Schema()
	require.NoError(t, err)
	files, err := fs.ReadDir(schema, ".")
	require.NoError(t, err)
	var out []string
	for _, f := range files {
		raw, err := fs.ReadFile(schema, f.Name())
		require.NoError(t, err)
		text := string(raw)
		for _, block := range createConcepts.FindAllStringSubmatch(text, -1) {
			for _, c := range columnOfTable.FindAllStringSubmatch(block[1], -1) {
				if !slices.Contains(out, c[1]) {
					out = append(out, c[1])
				}
			}
		}
		for _, m := range columnAdded.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(out, m[1]) {
				out = append(out, m[1])
			}
		}
		for _, m := range columnDropped.FindAllStringSubmatch(text, -1) {
			out = slices.DeleteFunc(out, func(name string) bool { return name == m[1] })
		}
	}
	require.NotEmpty(t, out, "no column of concepts begins with lease_")
	return out
}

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

// SECURITY.md counts the lease columns as the migrations this binary carries declare them: the
// figure is typed once in the page, and a ninth column — or another number in the page — is red
// here. Files alone: no server, no configuration.
func TestSecurityPageCountsTheLeaseColumns(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "SECURITY.md"))
	require.NoError(t, err)
	page := strings.Join(strings.Fields(string(raw)), " ")
	said := pageLeaseCount.FindAllStringSubmatch(page, -1)
	require.Len(t, said, 1, "SECURITY.md types the count of the lease columns once")

	columns := declaredLeaseColumns(t)
	require.Equal(t, len(columns), numberOf(t, said[0][1]),
		"SECURITY.md counts the lease columns of concepts as the migrations declare them: %s", strings.Join(columns, ", "))
	for _, named := range []string{"lease_token", "lease_holder", "lease_claimed_at", "lease_until", "lease_announced_at"} {
		require.Contains(t, columns, named)
		require.Contains(t, page, "`"+named+"`", "SECURITY.md names the column %s", named)
	}

	// The store's own list of the lease columns names every one the migrations declare, and none
	// they do not: the two never drift apart.
	for _, c := range columns {
		require.Contains(t, leaseColumns, c)
	}
	for _, name := range regexp.MustCompile(`lease_[a-z_]+`).FindAllString(leaseColumns, -1) {
		require.Contains(t, columns, name)
	}
}
