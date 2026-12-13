package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// QUICKSTART.md is the page a person reads before the README: from the install to
// the first answer, one command a step with what it printed. It is held to what it
// repeats: it stays short; a command is the README's and the landing's, and it
// parses through the CLI's own tree with the flags it names; a link resolves; the
// note and the title it quotes are the example's; no release's number, no tool the
// catalog lacks and no token is on it. Files and the CLI alone: no server.
const (
	quickstartPage  = "../../QUICKSTART.md"
	quickstartWords = 1000
	// quickstartPointer links the page from the root of the tree.
	quickstartPointer = "[QUICKSTART.md](QUICKSTART.md)"
	// quickstartExample is what `capsa example` writes: the bundle the page asks about.
	quickstartExample = "../../internal/example"
)

var (
	// quickstartFence is a fenced block: its language and its lines.
	quickstartFence = regexp.MustCompile("(?s)```([a-z]*)\n(.*?)```")
	// quickstartFlag is a long flag of a command line.
	quickstartFlag = regexp.MustCompile(`(?:^|\s)(--[a-z][a-z0-9-]*)`)
	// landingBlock is the landing's block of commands, its lines in the element's text.
	landingBlock = regexp.MustCompile(`(?s)<code id="compose">(.*?)</code>`)
	// quickstartLink is a markdown link's target.
	quickstartLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	// quickstartHeading is a heading of the README: the anchor a link names.
	quickstartHeading = regexp.MustCompile(`(?m)^#+ (.+)$`)
	// quickstartHit is the first hit as the page names it: a path and a title.
	quickstartHit = regexp.MustCompile("`(concepts/[a-z-]+)`: \\*([^*]+)\\*")
	// quickstartBundleTitle is the bundle's title as `capsa stats` prints it.
	quickstartBundleTitle = regexp.MustCompile(`"title": "([^"]+)",`)
)

// TestQuickstartIsOnePage holds the page to its bound of words.
func TestQuickstartIsOnePage(t *testing.T) {
	page := readmeBytes(t, quickstartPage)
	require.LessOrEqual(t, len(strings.Fields(page)), quickstartWords, "QUICKSTART.md is one short page")
}

// TestQuickstartCommandsParse runs every command of the page with --help through
// the CLI's own tree: the command is known, and each flag it names is one it
// takes. The landing's lines are the page's, and every command of the page is
// the README's.
func TestQuickstartCommandsParse(t *testing.T) {
	commands := quickstartCommands(t)
	require.NotEmpty(t, commands, "QUICKSTART.md has commands")
	for _, line := range landingCommands(t) {
		require.Contains(t, quickstartLines(t), line, "the landing's %q is a line of QUICKSTART.md", line)
	}
	readme := squashed(readmeBytes(t, "../../README.md"))
	for _, command := range commands {
		require.True(t, strings.Contains(readme, squashed(command)), "QUICKSTART.md: %q is the README's", command)
		args := strings.Fields(command)
		code, out := runArgs(t, append(args[1:], "--help")...)
		require.Zero(t, code, "QUICKSTART.md: %q through the CLI's own tree", command)
		require.Contains(t, out.stdout, "Usage:", "QUICKSTART.md: %q is a command", command)
		for _, flag := range quickstartFlag.FindAllString(command, -1) {
			require.Contains(t, out.stdout, strings.TrimSpace(flag)+" ",
				"QUICKSTART.md: %q names %s, which the command does not take", command, flag)
		}
	}
}

// quickstartLines is every line of a bash block of the page, as it is written.
func quickstartLines(t *testing.T) (lines []string) {
	t.Helper()
	for _, block := range quickstartFence.FindAllStringSubmatch(readmeBytes(t, quickstartPage), -1) {
		if block[1] == "bash" {
			for line := range strings.SplitSeq(block[2], "\n") {
				if line = strings.TrimSpace(line); line != "" {
					lines = append(lines, line)
				}
			}
		}
	}
	return lines
}

// quickstartCommands is each line of the page that runs capsa.
func quickstartCommands(t *testing.T) (commands []string) {
	t.Helper()
	for _, line := range quickstartLines(t) {
		if strings.HasPrefix(line, "capsa ") {
			commands = append(commands, line)
		}
	}
	return commands
}

// landingCommands is each line of the landing's block of commands.
func landingCommands(t *testing.T) (lines []string) {
	t.Helper()
	landing := readmeBytes(t, "../../site/index.html")
	block := landingBlock.FindStringSubmatch(landing)
	require.NotNil(t, block, "site/index.html: the landing's block of commands")
	for line := range strings.SplitSeq(block[1], "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestQuickstartNamesWhatIsThere holds every link, the example it quotes, the
// tools it names and the absence of a release's number and of a token.
func TestQuickstartNamesWhatIsThere(t *testing.T) {
	page := readmeBytes(t, quickstartPage)
	require.Empty(t, installReleases(page), "QUICKSTART.md names no release's number: it shows X.Y.Z")
	require.NotContains(t, page, "sk-capsa-", "QUICKSTART.md carries no token")

	readme := readmeBytes(t, "../../README.md")
	anchors := map[string]bool{}
	for _, heading := range quickstartHeading.FindAllStringSubmatch(readme, -1) {
		anchors[quickstartAnchor(heading[1])] = true
	}
	for _, link := range quickstartLink.FindAllStringSubmatch(page, -1) {
		file, anchor, _ := strings.Cut(link[1], "#")
		_, err := os.Stat(filepath.Join("..", "..", file))
		require.NoError(t, err, "QUICKSTART.md links to %s, which is not there", link[1])
		if anchor != "" {
			require.True(t, anchors[anchor], "QUICKSTART.md links to %s: no heading of README.md makes that anchor", link[1])
		}
	}

	// The note of the first answer, and the bundle's title: the example's, where capsa example reads them.
	hit := quickstartHit.FindStringSubmatch(page)
	require.NotNil(t, hit, "QUICKSTART.md names the first hit: a path in a code span, then a title in emphasis")
	require.Contains(t, readmeBytes(t, filepath.Join(quickstartExample, hit[1]+".md")), "title: "+hit[2],
		"QUICKSTART.md: %s is titled %q in the example", hit[1], hit[2])
	title := quickstartBundleTitle.FindStringSubmatch(page)
	require.NotNil(t, title, "QUICKSTART.md quotes the bundle's title as capsa stats prints it")
	require.Contains(t, readmeBytes(t, filepath.Join(quickstartExample, "index.md")), `title: "`+title[1]+`"`,
		"QUICKSTART.md: the example's bundle is titled %q", title[1])

	catalog := installScopes(t)
	for _, name := range installTool.FindAllString(page, -1) {
		require.Contains(t, catalog, name, "QUICKSTART.md names %s, which is not in the catalog", name)
	}
}

// quickstartAnchor is the anchor a heading makes: lower case, a dash for a space,
// and no other punctuation.
func quickstartAnchor(heading string) string {
	return strings.ReplaceAll(strings.ToLower(heading), " ", "-")
}

// TestQuickstartIsPointedTo holds the one line the README and llms.txt give the page.
func TestQuickstartIsPointedTo(t *testing.T) {
	require.Contains(t, readmeBytes(t, "../../README.md"),
		"New here? "+quickstartPointer+": ten minutes from the install to the first answer.",
		"the README's first screen points to the page")
	require.Contains(t, readmeBytes(t, "../../llms.txt"), quickstartPointer, "llms.txt points to the page")
}
