package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A line is cut at a rune's edge and a blank line is nothing to quote.
func TestCutDigestLine(t *testing.T) {
	assert.Equal(t, "x", cutDigestLine("  x  ", 10), "a line within the bound is kept, trimmed")
	assert.Equal(t, "", cutDigestLine("   ", 10))
	long := strings.Repeat("д", 150) // 300 bytes
	cut := cutDigestLine(long, 200)
	assert.Len(t, []rune(cut), 100)
	assert.Equal(t, strings.Repeat("д", 100), cut)
}

// A change that drops lines alone quotes the first dropped one; a difference too large to align counts both
// middles whole; equal texts differ by nothing.
func TestDiffOf(t *testing.T) {
	before := "a\nb\nc\nd\n"
	bytes, first := diffOf(before, "a\nd\n", false)
	assert.Equal(t, 4, bytes, "b and c with their newlines")
	assert.Equal(t, "b", first)

	bytes, first = diffOf(before, before, false)
	assert.Zero(t, bytes)
	assert.Equal(t, "", first)

	bytes, first = diffOf("", "x\n", true)
	assert.Equal(t, 2, bytes)
	assert.Equal(t, "x", first)

	// Too large a pair to align — over diffCellsMax cells — is counted whole: every line of both middles, though
	// all but two of each are the same.
	oldMid, newMid := make([]string, 1200), make([]string, 1200)
	for i := range oldMid {
		oldMid[i], newMid[i] = fmt.Sprintf("same %d", i), fmt.Sprintf("same %d", i)
	}
	oldMid[0], oldMid[1199], newMid[0], newMid[1199] = "a", "c", "b", "d"
	oldText, newText := strings.Join(oldMid, "\n"), strings.Join(newMid, "\n")
	bytes, _ = diffOf(oldText, newText, false)
	assert.Equal(t, len(oldText)+len(newText)+2, bytes)

	_, first = diffOf("---\ntype: Host\n---\n\n# A\n\nx\n", "---\ntype: Host\nstatus: deprecated\n---\n\n# A\n\nx\n", false)
	assert.Equal(t, "status: deprecated", first, "blank lines and delimiters are passed over")
}
