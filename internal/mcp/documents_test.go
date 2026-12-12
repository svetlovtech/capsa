package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The documents count what changes. The README and the setup skill say how
// many tools a token sees, and a number written by hand drifts: the skill
// said 18 and 20 against the README's 17 (read 2026-12-08). The count is read
// here from tools/list itself — the sets TestCatalogTable measures — and each
// phrase is named as its document writes it, with the number left out: a
// rewrite that moves a phrase fails the test, and never the reader.

const (
	documentREADME     = "README.md"
	documentSetupSkill = "skills/capsa-setup/SKILL.md"
	documentLanding    = "site/index.html"
	documentLlms       = "llms.txt"

	// setupSkillLines is the length of the setup skill: a checklist, and what
	// it does not hold is docs/troubleshooting.md's.
	setupSkillLines = 150

	// curateSkillLines is the length of the curate skill: a checklist over the bundle's review, left
	// where the review brought it — shorter or equal.
	curateSkillLines = 95
)

// document is a file of the repository, by its path from the root.
func document(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", path))
	require.NoError(t, err)
	return string(raw)
}

// countWord is n as a document writes it: seventeen, and eighteenth.
func countWord(t *testing.T, n int) (cardinal, ordinal string) {
	t.Helper()
	cardinals := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
		"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}
	ordinals := []string{"zeroth", "first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth",
		"tenth", "eleventh", "twelfth", "thirteenth", "fourteenth", "fifteenth", "sixteenth", "seventeenth", "eighteenth",
		"nineteenth", "twentieth"}
	require.GreaterOrEqual(t, n, 0, "a count is not negative")
	require.LessOrEqual(t, n, 29, "a count past twenty-nine is written with its digits: extend countWord or the phrase")
	if n <= len(cardinals)-1 {
		return cardinals[n], ordinals[n]
	}
	return "twenty-" + cardinals[n-20], "twenty-" + ordinals[n-20]
}

// listedCount is how many tools a token sees under these groups — nil: the
// installation's own, every group that is on by default.
func listedCount(t *testing.T, tok *store.Token, groups []string) int {
	t.Helper()
	tools, _ := listedTools(t, tok, groups)
	return len(tools.Tools)
}

// TestDocumentsCountTheCatalog holds what the README and the skill say of the
// catalog to the catalog.
func TestDocumentsCountTheCatalog(t *testing.T) {
	onByDefault := listedCount(t, allScopes, nil)
	reader := listedCount(t, scopeProfiles[0].token(), nil)
	writer := listedCount(t, scopeProfiles[1].token(), nil)
	every := listedCount(t, scopeProfiles[2].token(), nil)
	withLiteral := listedCount(t, allScopes, []string{GroupMemory, GroupTasks, GroupLint, GroupLiteral})
	require.Equal(t, onByDefault+1, withLiteral, "memory_grep is the one tool that is off by default")

	cardinal, _ := countWord(t, onByDefault)
	_, ordinal := countWord(t, withLiteral)
	first := strings.ToUpper(cardinal[:1]) + cardinal[1:]
	article := "a"
	if strings.ContainsRune("aeiou", rune(ordinal[0])) {
		article = "an"
	}
	for _, d := range []struct {
		path    string
		phrases []string
	}{
		{documentREADME, []string{
			first + " tools on by default — three groups",
			fmt.Sprintf("with %s tools on by default and %s %s, `memory_grep`, opt-in", cardinal, article, ordinal),
			fmt.Sprintf("a `read` token sees %d tools, `read` + `write` %d, every scope %d", reader, writer, every),
		}},
		{documentSetupSkill, []string{
			fmt.Sprintf("a `read,write` token sees %s tools on by default", cardinal),
		}},
	} {
		text := strings.ToLower(document(t, d.path))
		for _, phrase := range d.phrases {
			phrase = strings.ToLower(phrase)
			require.True(t, strings.Contains(text, phrase),
				"%s no longer says %q: move the phrase there or here", d.path, phrase)
		}
	}
}

// TestSetupSkillStaysAChecklist holds the skill to its length and to its pointer.
func TestSetupSkillStaysAChecklist(t *testing.T) {
	skill := document(t, documentSetupSkill)
	lines := strings.Count(strings.TrimSuffix(skill, "\n"), "\n") + 1
	require.LessOrEqual(t, lines, setupSkillLines,
		"the skill grows past a checklist: what it adds belongs in docs/troubleshooting.md")
	require.Contains(t, skill, "](../../docs/troubleshooting.md)")
}

// releaseNumber is a capsa release's number as a document might install it:
// a tag of go install, an image's tag, a package's file name — or bare.
var releaseNumber = regexp.MustCompile(`@v[0-9]+\.[0-9]+\.[0-9]+|releases/tag/v[0-9]+\.[0-9]+\.[0-9]+|capsa:[0-9]+\.[0-9]+\.[0-9]+|capsa_[0-9]+\.[0-9]+\.[0-9]+_|\b0\.[0-9]+\.[0-9]+\b`)

// releasesNamed is every release's number a text carries, bare or in a
// command. A number that continues another — the last three of a loopback
// address, the image tag of the server — is part of it, not a release.
func releasesNamed(text string) (found []string) {
	for _, at := range releaseNumber.FindAllStringIndex(text, -1) {
		if before := at[0] - 1; before >= 0 && strings.ContainsAny(text[before:before+1], ".0123456789v") {
			continue
		}
		found = append(found, text[at[0]:at[1]])
	}
	return found
}

// TestDocumentsNameNoRelease holds the README, the skill, the landing and
// llms.txt to one rule: no document names a version — a named one ages. The
// current release is on releases/latest; a tag is written only where the
// release gate reads it: server.json, the compose file's default tag,
// docs/releases.md.
func TestDocumentsNameNoRelease(t *testing.T) {
	for _, path := range []string{documentREADME, documentSetupSkill, documentLanding, documentLlms} {
		found := releasesNamed(document(t, path))
		require.Empty(t, found, "%s names a release's number: it lives on releases/latest", path)
	}
}

// toolName is a tool's name as a skill writes it: memory_*, task_*, okf_*.
var toolName = regexp.MustCompile(`\b(?:memory|task|okf)_[a-z_]+\b`)

// TestSkillsAreHeldToTheCatalog reads every skill under skills/: its
// frontmatter names it as its directory and says when to use it, and every
// tool it names is in the catalog — every group on, so a skill may name the
// opt-in one. A skill that names a tool that is not there sends an agent
// into an unknown tool.
func TestSkillsAreHeldToTheCatalog(t *testing.T) {
	tools, _ := listedTools(t, allScopes, []string{GroupMemory, GroupTasks, GroupLint, GroupLiteral})
	known := map[string]bool{}
	for _, tool := range tools.Tools {
		known[tool.Name] = true
	}
	for _, path := range skillPaths(t) {
		dir, skill := filepath.Base(filepath.Dir(path)), document(t, path)
		front := ""
		if before, rest, ok := strings.Cut(skill, "---\n"); ok && before == "" {
			front, _, _ = strings.Cut(rest, "\n---\n")
		}
		require.True(t, strings.Contains("\n"+front+"\n", "\nname: "+dir+"\n"), "%s: its frontmatter does not name it %s", path, dir)
		description := ""
		for line := range strings.SplitSeq(front, "\n") {
			if value, ok := strings.CutPrefix(line, "description:"); ok {
				description = strings.TrimSpace(value)
			}
		}
		require.NotEmpty(t, description, "%s: its frontmatter has no description — when to use it", path)
		for _, name := range toolName.FindAllString(skill, -1) {
			require.True(t, known[name], "%s names %s, which is not a tool of the catalog", path, name)
		}
	}
}

// consoleSources is the console's sources, by their path from the root.
const consoleSources = "internal/adminui/ui/src"

// consoleRemovedTools names a tool that left where a text of the console says it left: the
// catalog has none of them. A name goes here only when a text names it as removed.
var consoleRemovedTools = []string{}

// unknownTools is every name shaped like a tool in text that the catalog has not and removed
// does not name.
func unknownTools(text string, known, removed map[string]bool) []string {
	var unknown []string
	for _, name := range toolName.FindAllString(text, -1) {
		if !known[name] && !removed[name] {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// TestConsoleIsHeldToTheCatalog reads every source of the console as
// TestSkillsAreHeldToTheCatalog reads the skills: a name shaped like a tool is
// in the catalog — every group on — or named as removed. A text of the
// console that names a tool that is not there sends a person to look for one
// an agent cannot call.
func TestConsoleIsHeldToTheCatalog(t *testing.T) {
	tools, _ := listedTools(t, allScopes, []string{GroupMemory, GroupTasks, GroupLint, GroupLiteral})
	known := map[string]bool{}
	for _, tool := range tools.Tools {
		known[tool.Name] = true
	}
	removed := map[string]bool{}
	for _, name := range consoleRemovedTools {
		removed[name] = true
	}
	root := filepath.Join("..", "..", consoleSources)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "no source under "+consoleSources)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, entry.Name()))
		require.NoError(t, err)
		unknown := unknownTools(string(raw), known, removed)
		require.Empty(t, unknown, "%s/%s names %s, which is not a tool of the catalog", consoleSources, entry.Name(), strings.Join(unknown, ", "))
	}

	// The rule itself: a name the catalog has not is named, and one a text names as removed is not.
	t.Run("the rule", func(t *testing.T) {
		known := map[string]bool{"memory_store": true}
		for _, c := range []struct{ text, removed, want string }{
			{"through memory_store", "", ""},
			{"through memory_put", "", "memory_put"},
			{"memory_put left: memory_store", "memory_put", ""},
		} {
			removed := map[string]bool{}
			if c.removed != "" {
				removed[c.removed] = true
			}
			got := strings.Join(unknownTools(c.text, known, removed), " ")
			require.Equal(t, c.want, got, c.text)
		}
	})
}

// TestCurateSkillPlansFirst holds the curate skill to its one promise: the
// plan is a section before the writes, and no write goes before the user's
// answer. And to the pass it walks: one read starts it — memory_health's
// review — a candidate is read once by its reason, age_days is no verdict, and
// the skill is no longer than the review left it.
func TestCurateSkillPlansFirst(t *testing.T) {
	skill := document(t, "skills/capsa-curate/SKILL.md")
	plan, _, ok := strings.Cut(skill, "## 4. What is written")
	require.True(t, ok, "the skill has no section of the writes")
	require.Contains(t, plan, "## 3. The plan", "the plan comes before the writes")
	for _, rule := range []string{
		"no write before the user's answer",
		"Never another holder's task",
		"Never a `human-reviewed` concept",
		"Never what the user did not approve",
		"A scheduler the client has can run the pass with this skill",
	} {
		require.Contains(t, skill, rule)
	}

	// The pass starts from the review: the first box of the checklist is its one read.
	_, whatIsThere, ok := strings.Cut(skill, "## 1. What is there")
	require.True(t, ok, "the skill has no section of what is there")
	first, _, _ := strings.Cut(strings.TrimLeft(whatIsThere, "\n"), "\n")
	require.Contains(t, first, "`memory_health` with `bundle` and `review: \"all\"`", "the pass starts from the review")
	for _, line := range []string{
		"`stale`: `memory_get` of the concept",
		"`shared_title`: `memory_get` of both",
		"`superseded_loop`, `links_to_deprecated`, `dangling_link`",
		"`okf_lint` with `bundle` and that `path`",
		"`island`: `memory_get` with `near: true`",
		"`stale: \"exclude\"`",
		"never a verdict",
		"`fix: \"none\"`",
		"`fix: \"dry_run\"`",
	} {
		require.Contains(t, skill, line)
	}
	require.LessOrEqual(t, strings.Count(skill, "\n"), curateSkillLines, "a line that the review made needless goes")
}

// skillPaths is the file of every skill: a directory under skills/ each.
func skillPaths(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)
	var paths []string
	for _, entry := range entries {
		if entry.IsDir() {
			paths = append(paths, "skills/"+entry.Name()+"/SKILL.md")
		}
	}
	require.NotEmpty(t, paths, "no skill under skills/")
	return paths
}
