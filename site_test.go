package capsa

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// landingTable is a figure of the landing's «What was measured»: each number
// of it, the row of docs/benchmark.md that states it and the column it is
// read from.
type landingTable struct {
	figure  string   // the figure, as the landing prints it
	numbers []string // each number of the figure, as the landing prints it
	day     string   // the day the landing prints beside it
	rows    []string // for each number, the first cell of the row that states it
	cells   []string // for each number, the column it is read from
}

var landingTables = []landingTable{
	{"19.6 % → 84.1 %", []string{"19.6 %", "84.1 %"}, "2026-12-11",
		[]string{
			"An identifier whole — the rule of every base made before",
			"Cut at its case boundaries and where a digit meets a letter — the default",
		}, []string{"R@5", "R@5"}},
	{"60.0 % and 64.3 %", []string{"60.0 %", "64.3 %"}, "2026-12-12",
		[]string{
			"The word search, the default: the normalised words, an English word reduced to its stem — 2026-12-12",
			"The word search, the default: the normalised words, an English word reduced to its stem — 2026-12-12",
		}, []string{"R@5", "R@10"}},
}

// landingWords is the figure the landing prints in words and the sentence of
// the README that states it.
type landingPair struct{ figure, says string }

var landingWords = landingPair{
	"0 LLM calls, 1 embeddings call",
	"**No model in retrieval.** A search costs one embeddings call and a sort.",
}

// The landing's figures are held by the pages that state them: a number the
// landing prints is the cell of its document's row, written as it is there
// and never rounded anew, its day is in that section, and a figure changed on
// one side alone fails here and names both. The page carries no style
// attribute. Files alone: no server, no configuration.
func TestLandingQuotesItsFigures(t *testing.T) {
	landing := file(t, "site/index.html")
	benchmark := file(t, "docs/benchmark.md")
	for _, f := range landingTables {
		require.Contains(t, landing, "<dt>"+f.figure+"</dt>", "site/index.html, «What was measured»")
		require.Len(t, f.rows, len(f.numbers))
		require.Len(t, f.cells, len(f.numbers))
		for i, number := range f.numbers {
			row, section := tableRow(t, benchmark, f.rows[i])
			assert.Equal(t, number, row[f.cells[i]], "site/index.html prints %s: docs/benchmark.md's row %q, in its column %s", number, f.rows[i], f.cells[i])
			assert.Contains(t, section, f.day, "docs/benchmark.md: the day of the row %q, which the landing prints as %s", f.rows[i], f.day)
		}
	}
	require.Contains(t, landing, "<dt>"+landingWords.figure+"</dt>", "site/index.html, «What was measured»")
	require.Contains(t, file(t, "README.md"), landingWords.says, "README.md, «Why capsa», which the landing quotes")
	assert.NotContains(t, landing, " style=", "site/index.html carries no style attribute")
}

func file(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(raw)
}

// tableRow is a row of a document's table by its first cell — its cells by
// the column they stand under — with the text of the section it is in: from
// the heading above it to the next.
func tableRow(t *testing.T, doc, first string) (cells map[string]string, section string) {
	t.Helper()
	lines := strings.Split(doc, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "| "+first+" |") {
			continue
		}
		head := i - 1
		for head > 0 && !strings.HasPrefix(lines[head], "|---") {
			head--
		}
		require.True(t, head >= 1 && head < i, "docs/benchmark.md: the header above the row %q", first)
		names, values := splitRow(lines[head-1]), splitRow(strings.ReplaceAll(line, "*", ""))
		require.Len(t, values, len(names), "docs/benchmark.md: the row %q, a cell by a column", first)
		cells = map[string]string{}
		for c, name := range names {
			cells[name] = values[c]
		}
		from, to := 0, len(lines)
		for j := head; j > 0; j-- {
			if strings.HasPrefix(lines[j-1], "# ") || strings.HasPrefix(lines[j-1], "## ") {
				from = j - 1
				break
			}
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(lines[j], "# ") || strings.HasPrefix(lines[j], "## ") {
				to = j
				break
			}
		}
		return cells, strings.Join(lines[from:to], "\n")
	}
	require.FailNow(t, "docs/benchmark.md: the row", first)
	return nil, ""
}

// splitRow is a table row's cells: the text between the bars, spaced once.
func splitRow(line string) (cells []string) {
	parts := strings.Split(line, "|")
	cells = make([]string, 0, len(parts)-2)
	for _, cell := range parts[1 : len(parts)-1] {
		cells = append(cells, strings.Join(strings.Fields(cell), " "))
	}
	return cells
}
