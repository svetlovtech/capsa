package capsa

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// llms.txt is the file a web chat reads first, by the convention of
// llmstxt.org (v2.1, read 2026-12-11): one H1 with the project's name, one
// blockquote that says what the project is, then H2 sections whose lists carry
// links, one line a link. The test holds the file to that shape and walks
// every link: a link that does not resolve in the tree fails here, with the
// section it stands in. The file quotes no figure — the README quotes the
// benchmark's, and a test holds each — so it carries no digit at all. The
// Pages workflow copies it into site/ at deploy, so the tree holds one copy.

const llmsTxt = "llms.txt"

// llmsSections are the file's H2 headings, in the order they are read in.
var llmsSections = []string{
	"Get capsa",
	"Use it from an agent",
	"Run it",
	"What it keeps",
	"Measure",
	"For a contributor",
	"What capsa is not",
}

// llmsHeading is an H2 of llms.txt.
var llmsHeading = regexp.MustCompile(`(?m)^## (.+)$`)

// llmsLink is a markdown link of llms.txt: the text and the target.
var llmsLink = regexp.MustCompile(`\[([^]]+)\]\(([^)\s]+)\)`)

func llmsBytes(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(llmsTxt)
	require.NoError(t, err)
	return string(raw)
}

// TestLlmsTxtHoldsToTheConvention holds the file to the convention's shape:
// the H1 first and alone, one blockquote beside it, the sections in their
// order, and a list of links in each.
func TestLlmsTxtHoldsToTheConvention(t *testing.T) {
	page := llmsBytes(t)
	lines := strings.Split(strings.TrimSuffix(page, "\n"), "\n")
	require.Equal(t, "# capsa", lines[0], "the first line is the H1 with the project's name")

	headings, blockquotes := 0, 0
	for _, line := range lines {
		if strings.HasPrefix(line, "# ") {
			headings++
		}
		if strings.HasPrefix(line, ">") {
			blockquotes++
		}
	}
	require.Equal(t, 1, headings, "one H1")
	require.Equal(t, 1, blockquotes, "one blockquote: the short summary of the project")

	got := make([]string, 0, len(llmsSections))
	for _, h := range llmsHeading.FindAllStringSubmatch(page, -1) {
		got = append(got, h[1])
	}
	require.Equal(t, llmsSections, got, "the sections, in the order they are read in")
}

// TestLlmsTxtWalksItsLinks walks every link of llms.txt: each is relative and
// resolves in the tree, and every section carries at least one. A fragment
// names a place in the file it follows; the file itself must be there.
func TestLlmsTxtWalksItsLinks(t *testing.T) {
	page := llmsBytes(t)
	section := ""
	perSection := map[string]int{}
	for _, line := range strings.Split(page, "\n") {
		if h := llmsHeading.FindStringSubmatch(line); h != nil {
			section = h[1]
			continue
		}
		for _, link := range llmsLink.FindAllStringSubmatch(line, -1) {
			perSection[section]++
			target, _, _ := strings.Cut(link[2], "#")
			require.NotEmpty(t, target, "llms.txt, %s: a link names a file", section)
			require.False(t, strings.Contains(target, "://"), "llms.txt, %s: %s is relative", section, link[2])
			require.NotRegexp(t, `^/`, target, "llms.txt, %s: %s resolves from the root of the repository", section, link[2])
			_, err := os.Stat(target)
			require.NoError(t, err, "llms.txt, %s: the link %s", section, link[2])
		}
	}
	require.GreaterOrEqual(t, len(perSection), len(llmsSections), "llms.txt: every section carries a link")
	require.NotEmpty(t, perSection["Get capsa"], "llms.txt: a reader starts at Get capsa")
}

// TestLlmsTxtQuotesNoFigure holds the file to no number at all: the README
// quotes the benchmark's figures and a test holds each, and a figure of its
// own would age. A day or a width is the documents' to carry.
func TestLlmsTxtQuotesNoFigure(t *testing.T) {
	require.NotRegexp(t, `\d`, llmsBytes(t), "llms.txt quotes no figure: none is needed here")
}

// TestLlmsTxtIsPublishedOnce keeps the one copy: the Pages workflow copies the
// root's llms.txt into site/ at deploy, so site/llms.txt is never committed —
// a second copy in the tree would drift from the root's. If one must stand in
// site/, it stands byte-equal to the root's, and this test says so.
func TestLlmsTxtIsPublishedOnce(t *testing.T) {
	_, err := os.Stat("site/llms.txt")
	require.True(t, os.IsNotExist(err),
		"site/llms.txt stands in the tree: drop it, or make it byte-equal to the root's — the Pages workflow copies the root's either way")
	workflow, err := os.ReadFile(".github/workflows/pages.yml")
	require.NoError(t, err)
	assert.Contains(t, string(workflow), "llms.txt",
		"the Pages workflow copies the root's llms.txt into site/ before it publishes")
}
