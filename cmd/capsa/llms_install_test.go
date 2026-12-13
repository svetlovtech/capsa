package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	capsamcp "github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/store"
)

// llms-install.md is the page an agent is given instead of the README, so it is
// held to what it repeats: a command is the README's or the setup skill's, a
// number is carried by the README or by the benchmark, a path is there, the
// tools are the catalog's, each with the scope it asks, and the page stays
// short. Files and the catalog over an in-memory transport: no server.
const (
	installPage = "../../llms-install.md"
	// installWords is the page's bound: 850 words, and 810 until 2026-12-11 — the day the page took
	// the bridge, the home's env file and the wizard's questions, each already within the old bound on
	// its own. A step that adds to the page gives its words back.
	installWords = 850
	// installRevision is the protocol revision the catalog is asked under.
	installRevision = "2026-07-28"
	installMissing  = "llms-install.md names %s, which is not there"
)

var (
	// installFence is a fenced block: its language and its lines.
	installFence = regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	// installSpan is an inline code span.
	installSpan = regexp.MustCompile("`([^`\n]+)`")
	// installCommand opens a command written in prose.
	installCommand = regexp.MustCompile(`^(?:capsa|docker|curl|go install|claude|git|ENV_FILE=|export) `)
	// installComment ends a line of a block with a note that is no command.
	installComment = regexp.MustCompile(`\s+#.*$`)
	// installFigure is a number: digits, its decimals aside.
	installFigure = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	// installRelease is a capsa release's number as a page names it: bare
	// (capsa's are 0.x.y), in a tag, an image or a package's file.
	installRelease = regexp.MustCompile(`@v[0-9]+\.[0-9]+\.[0-9]+|releases/tag/v[0-9]+\.[0-9]+\.[0-9]+|capsa:[0-9]+\.[0-9]+\.[0-9]+|capsa_[0-9]+\.[0-9]+\.[0-9]+_|\b0\.[0-9]+\.[0-9]+\b`)
	// installPercent is a measured share: it keeps its day on its line.
	installPercent = regexp.MustCompile(`\d\s?%`)
	installDay     = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	// installPath is a path of the tree as a document writes it.
	installPath = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`)
	// installTool is a tool's name anywhere in a text.
	installTool = regexp.MustCompile(`\b(?:memory|task|okf)_[a-z_]+\b`)
	// installToolLine is a line of the tools, its backticks aside: the name
	// and the scope it asks.
	installToolLine = regexp.MustCompile(`^- ([a-z_]+) \((read|write|any token)\)`)
	// installLink is a markdown link's target.
	installLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	// installHeading is a section of the page.
	installHeading = regexp.MustCompile(`(?m)^## (.+)$`)
)

// TestLlmsInstallHoldsToItsSources holds the install page to the README, the
// setup skill, the benchmark and the catalog.
func TestLlmsInstallHoldsToItsSources(t *testing.T) {
	page := readmeBytes(t, installPage)
	require.LessOrEqual(t, len(strings.Fields(page)), installWords, "the install page is one short page")

	readme := squashed(readmeBytes(t, "../../README.md"))
	sources := readme + "\n" + squashed(readmeBytes(t, filepath.Join("..", "..", "skills", "capsa-setup", "SKILL.md")))
	for _, command := range installCommands(page) {
		require.Contains(t, sources, squashed(command), "llms-install.md: %q is in neither the README nor the setup skill", command)
	}
	require.Empty(t, installReleases(page), "llms-install.md names a release's number: it lives on releases/latest")

	benchmark := squashed(readmeBytes(t, filepath.Join("..", "..", "docs", "benchmark.md")))
	carried := map[string]bool{}
	for _, source := range []string{readme, benchmark} {
		for _, number := range installFigure.FindAllString(source, -1) {
			carried[number] = true
		}
	}
	for _, number := range installFigure.FindAllString(page, -1) {
		require.True(t, carried[number], "llms-install.md quotes %s: neither README.md nor docs/benchmark.md carries it", number)
	}
	for line := range strings.SplitSeq(page, "\n") {
		if installPercent.MatchString(line) {
			require.True(t, installDay.MatchString(line), "a share keeps its day on the page: %q", line)
		}
	}

	installHoldsTools(t, page, installScopes(t))
	installHoldsPaths(t, page)

	require.Contains(t, readmeBytes(t, "../../README.md"), "give it [llms-install.md](llms-install.md)",
		"the README's first screen gives the page to an agent")
	require.Contains(t, readmeBytes(t, "../../site/index.html"), "https://github.com/svetlovtech/capsa/blob/main/llms-install.md",
		"the landing links to the page beside its link to the README")
}

// installCommands is every command of the page: a line of a fenced block and
// a command written in prose, each without the note that follows it.
func installCommands(page string) (commands []string) {
	for _, block := range installFence.FindAllStringSubmatch(page, -1) {
		for line := range strings.SplitSeq(block[1], "\n") {
			if line = strings.TrimSpace(installComment.ReplaceAllString(line, "")); line != "" {
				commands = append(commands, line)
			}
		}
	}
	for _, s := range installSpan.FindAllStringSubmatch(page, -1) {
		if installCommand.MatchString(s[1]) {
			commands = append(commands, s[1])
		}
	}
	return commands
}

// installReleases is every release's number the page names. A number that
// continues another — the last three of a loopback address, the image tag of
// the server — is part of it, not a release.
func installReleases(page string) (found []string) {
	for _, number := range installRelease.FindAllStringIndex(page, -1) {
		if before := number[0] - 1; before >= 0 && strings.ContainsAny(page[before:before+1], ".0123456789v") {
			continue
		}
		found = append(found, page[number[0]:number[1]])
	}
	return found
}

// installListed is tools/list as a token of these scopes sees it, every group
// on, over an in-memory transport.
func installListed(t *testing.T, scopes ...string) (names []string) {
	t.Helper()
	srv := capsamcp.New(nil, &capsamcp.Options{Version: "test", Groups: append(slices.Clone(capsamcp.AllGroups), capsamcp.GroupLiteral)})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, &store.Token{Name: "install", Scopes: scopes}, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: "measure", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: installRevision})
	require.NoError(t, err)
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, cs.Close())
	cancel()
	require.NoError(t, <-done)
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// installScopes is the catalog with the scope each tool asks: a read token and
// a write token are listed what their scope opens; a token of no tool scope,
// what is every token's.
func installScopes(t *testing.T) map[string]string {
	t.Helper()
	scopes := map[string]string{}
	for _, set := range []struct{ scope string }{{store.ScopeRead}, {store.ScopeWrite}} {
		for _, name := range installListed(t, set.scope) {
			scopes[name] = set.scope
		}
	}
	for _, name := range installListed(t, store.ScopeAdmin) {
		scopes[name] = "any token"
	}
	return scopes
}

// installHoldsTools holds the page's list to the catalog: one line a tool,
// every tool, the scope each asks, and no name the catalog does not have.
func installHoldsTools(t *testing.T, page string, catalog map[string]string) {
	t.Helper()
	_, rest, found := strings.Cut(page, "\n## The tools\n")
	require.True(t, found, "llms-install.md has no section of the tools")
	tools, _, found := strings.Cut(rest, "\n## ")
	require.True(t, found, "llms-install.md: a section follows the tools")
	var listed []string
	for line := range strings.SplitSeq(tools, "\n") {
		if tool := installToolLine.FindStringSubmatch(strings.ReplaceAll(line, "`", "")); tool != nil {
			listed = append(listed, tool[1])
			require.Equal(t, catalog[tool[1]], tool[2], "llms-install.md: the scope %s asks", tool[1])
		}
	}
	slices.Sort(listed)
	require.Equal(t, installListed(t, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin), listed,
		"llms-install.md lists the catalog's tools, one a line, and no other")
	for _, name := range installTool.FindAllString(page, -1) {
		require.Contains(t, catalog, name, installMissing, name)
	}
}

// installHoldsPaths holds every path of the page, in a code span or a link,
// and every skill's to the tree.
func installHoldsPaths(t *testing.T, page string) {
	t.Helper()
	holds := func(target []string) {
		path, _, _ := strings.Cut(target[1], "#")
		if installPath.MatchString(path) && (strings.Contains(path, "/") || strings.HasSuffix(path, ".md")) {
			_, err := os.Stat(filepath.Join("..", "..", path))
			require.NoError(t, err, installMissing, path)
		}
	}
	for _, span := range installSpan.FindAllStringSubmatch(page, -1) {
		holds(span)
	}
	for _, link := range installLink.FindAllStringSubmatch(page, -1) {
		holds(link)
	}
	entries, err := os.ReadDir(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			require.Contains(t, page, "skills/"+entry.Name()+"/SKILL.md", "llms-install.md names every skill by its path")
		}
	}
}

// TestLlmsInstallKeepsItsOrder holds the page to the order it is read in.
func TestLlmsInstallKeepsItsOrder(t *testing.T) {
	want := []string{"Install", "Check", "The client's entry", "Keep it safe", "The first five minutes", "The tools", "The skills", "The contract"}
	headings := installHeading.FindAllStringSubmatch(readmeBytes(t, installPage), -1)
	got := make([]string, 0, len(headings))
	for _, heading := range headings {
		got = append(got, heading[1])
	}
	require.Equal(t, want, got)
}
