package mcp

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The sources docs/mcp.md's «Loading on demand» read on 2026-12-31, as its
// table names them: a row each.
var loadingOnDemandRows = []string{
	"The revision in force",
	"The Go SDK",
	"OpenCode v2.6.7",
	"Claude Code",
	"Cursor",
	"capsa's own hub",
}

const (
	loadingDay          = "2026-12-31"
	loadingVerdict      = "nothing to build until a client asks"
	claudeInstructions  = 4096 // the characters Claude Code keeps of server instructions and of an upfront tool's description
	githubPinned        = `^v\d+\.\d+\.\d+$|^[0-9a-f]{40}$`
	loadingHeading      = "### Loading on demand"
	loadingLinkPattern  = `\]\(([^)\s]+)\)`
	loadingRevisionLine = `^\*\*([0-9]{4}-[0-9]{2}-[0-9]{2}) is the revision in force\*\*`
)

var (
	loadingLink     = regexp.MustCompile(loadingLinkPattern)
	loadingRevision = regexp.MustCompile(loadingRevisionLine)
	loadingTag      = regexp.MustCompile(githubPinned)
)

// loadingSection is the text of docs/mcp.md's «Loading on demand», from its
// heading to the next heading of any level.
func loadingSection(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(docsFile)
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")
	start := slices.Index(lines, loadingHeading)
	require.NotEqual(t, -1, start, "%s has the heading %q", docsFile, loadingHeading)
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n")
}

// goSDKPin is the version of the Go SDK go.mod pins.
func goSDKPin(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	require.NoError(t, err)
	for line := range strings.SplitSeq(string(raw), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "github.com/modelcontextprotocol/go-sdk" {
			return fields[1]
		}
	}
	t.Fatal("go.mod pins the Go SDK")
	return ""
}

// TestLoadingOnDemandIsReadOnTheDay holds docs/mcp.md's «Loading on demand» to
// its sources: the day it names, its verdict, a row a source — and every link
// standing as text, which is all a reader can check without the network: a
// page that moves is pinned (a tag on GitHub, the SDK's version go.mod names,
// the revision §1 names in force), and a relative one is a file of the tree.
// The test fetches nothing.
func TestLoadingOnDemandIsReadOnTheDay(t *testing.T) {
	section := loadingSection(t)
	for _, row := range loadingOnDemandRows {
		require.Contains(t, section, "| "+row, "the table has a row for %s", row)
	}
	require.Contains(t, section, "Read on "+loadingDay+":", "the subsection names the day it was read")
	require.Contains(t, section, loadingVerdict, "the subsection says what is built")
	require.Contains(t, section, "CAPSA_MCP_CATALOG_PAGE", "the setting a client would ask for is named")

	revision := ""
	require.NotContains(t, section, "/specification/draft/", "no link names the draft: a draft moves")
	raw, err := os.ReadFile(docsFile)
	require.NoError(t, err)
	for line := range strings.SplitSeq(string(raw), "\n") {
		if m := loadingRevision.FindStringSubmatch(line); m != nil {
			revision = m[1]
			break
		}
	}
	require.NotEmpty(t, revision, "%s §1 names the revision in force", docsFile)
	sdk := goSDKPin(t)

	links := loadingLink.FindAllStringSubmatch(section, -1)
	require.GreaterOrEqual(t, len(links), len(loadingOnDemandRows), "a source is linked at least once")
	for _, m := range links {
		target, _, _ := strings.Cut(m[1], "#")
		require.NotEmpty(t, target, "a link names a page, not an anchor alone")
		if !strings.Contains(target, "://") {
			_, err := os.Stat(filepath.Join(filepath.Dir(docsFile), filepath.FromSlash(target)))
			require.NoError(t, err, "a relative link is a file of the tree: %s", target)
			continue
		}
		u, err := url.Parse(target)
		require.NoError(t, err)
		require.Equal(t, "https", u.Scheme, "%s", target)
		require.NotEmpty(t, u.Host, "%s", target)
		switch u.Hostname() {
		case "github.com":
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			require.GreaterOrEqual(t, len(parts), 4, "%s names a ref", target)
			require.True(t, loadingTag.MatchString(parts[3]), "%s names a tag or a commit, never a branch", target)
		case "pkg.go.dev":
			require.Contains(t, u.Path, "go-sdk@"+sdk, "%s names the SDK's version go.mod pins", target)
		case "modelcontextprotocol.io":
			require.Contains(t, u.Path, "/"+revision+"/", "%s names the revision in force", target)
		case "code.claude.com", "cursor.com":
			require.NotEmpty(t, u.Path, "%s names a client's page", target)
		default:
			t.Fatalf("a link of the subsection names a host the test does not know: %s", target)
		}
	}
}

// TestLoadingOnDemandInstructionsStandWhole holds the claim the subsection
// makes of Claude Code: it cuts server instructions at 4 096 characters, and
// capsa's are held under that — by the ratchet's ceiling and by the kept file.
func TestLoadingOnDemandInstructionsStandWhole(t *testing.T) {
	require.LessOrEqual(t, maxInstructionsChars, claudeInstructions, "the ratchet's ceiling stands under Claude Code's cut")
	kept := readKept(t)
	require.LessOrEqual(t, kept.InstructionsBytes, claudeInstructions, "the kept instructions stand under Claude Code's cut")
	require.LessOrEqual(t, kept.InstructionsEightBytes, claudeInstructions, "the eight rules stand under it")
	require.LessOrEqual(t, kept.InstructionsSevenBytes, claudeInstructions, "the seven rules stand under it")
}
