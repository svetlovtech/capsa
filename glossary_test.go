package capsa

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The fixed list of terms docs/glossary.md must hold, in the order of the page
// (alphabetical). A term leaves this list only when the documents stop naming
// it; a term added to the documents is added here.
var glossaryTerms = []string{
	"base",
	"bundle",
	"byte budget",
	"capsa init",
	"chunk",
	"compose file",
	"concept",
	"consolidation",
	"corpus",
	"cursor",
	"Document",
	"embeddings model",
	"env file",
	"episode",
	"frontmatter",
	"home",
	"hybrid",
	"inbox",
	"instance",
	"lease",
	"ledger",
	"near edge",
	"OKF",
	"plugin",
	"recipe (v1, v2, v3)",
	"reranker",
	"scope (read, write, admin)",
	"status (draft, stable, deprecated)",
	"task",
	"token",
	"trust tier",
	"type",
	"vector search",
	"width",
	"word search (BM25)",
}

var glossaryLink = regexp.MustCompile(`\[[^\]]*\]\([^)]+\)`)

// The glossary names each term once, in one to three sentences taken from what
// the documents already say, with a link to the page that says more; the
// README links it once. Whether every link resolves is
// scripts/doc-links.py's question.
func TestGlossaryNamesEveryTerm(t *testing.T) {
	raw, err := os.ReadFile("docs/glossary.md")
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")

	h1, term := 0, -1
	starts := []int{}
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "### "):
			name := strings.TrimPrefix(line, "### ")
			require.Less(t, term, len(glossaryTerms)-1,
				"docs/glossary.md:%d: the page holds more terms than the fixed list names", i+1)
			require.Equal(t, glossaryTerms[term+1], name,
				"docs/glossary.md:%d: the terms stand in the order of the fixed list", i+1)
			term++
			starts = append(starts, i)
		case strings.HasPrefix(line, "# "):
			h1++
		case strings.HasPrefix(line, "## "):
			t.Fatalf("docs/glossary.md:%d: a term is a ### heading; the page holds one H1 and no other level", i+1)
		}
	}
	require.Equal(t, 1, h1, "the page holds one H1")
	require.Equal(t, len(glossaryTerms)-1, term, "every term of the fixed list has its heading")

	for n, start := range starts {
		end := len(lines)
		if n+1 < len(starts) {
			end = starts[n+1]
		}
		section := strings.Join(lines[start+1:end], "\n")
		require.Regexp(t, glossaryLink, section,
			"the %q section carries a link to the page that says more", glossaryTerms[n])
	}

	readme, err := os.ReadFile("README.md")
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(readme), "[the glossary](docs/glossary.md)"),
		"the README links the glossary once")
}
