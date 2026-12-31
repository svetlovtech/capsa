package mcp

// The agreement — the server's built-in instructions — as the tests hold it: its nine rules by
// their opening words, what a scope set keeps of them, the house's text after it.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ruleOpenings are the nine rules by their opening words, in their order: the contract.
var ruleOpenings = []string{
	"**Search before you decide.**",
	"**Read whole what matters.**",
	"**A task is a capsa task.**",
	"**Store while you still have the context.**",
	"**One fact to one document.**",
	"**Name the source.**",
	"**capsa is the store.**",
	"**No secrets.**",
	"**Batch reads.**",
}

// ruleIndex is where a text carries a rule, numbered at its place; -1 when it does not.
func ruleIndex(text string, place int, opening string) int {
	return strings.Index(text, fmt.Sprintf("\n\n%d. %s", place, opening))
}

// namedTool is a tool's name as the instructions write it: between backticks.
var namedTool = regexp.MustCompile("`([a-z_]+)`")

// numbered is a rule's number in the agreement: after a blank line, a digit and the bold opening.
var numbered = regexp.MustCompile(`(?:^|\n\n)([1-9])\. \*\*`)

// inOrder says whether every place holds its rule, each after the one before.
func inOrder(text string, rules []string) (int, bool) {
	at := 0
	for i, opening := range rules {
		n := ruleIndex(text, i+1, opening)
		if n <= at {
			return i + 1, false
		}
		at = n
	}
	return 0, true
}

// opensWithCount says whether the text opens by naming n rules.
func opensWithCount(text string, n int) bool {
	return strings.HasPrefix(text, fmt.Sprintf("capsa is the memory of this workspace. Work with it by %s rules, whatever the task.\n\n1. ", ruleCountWords[n]))
}

// openingCount is the count the opening line names; ok false when it names none.
func openingCount(text string) (int, bool) {
	_, after, found := strings.Cut(text, "Work with it by ")
	if !found {
		return 0, false
	}
	word, _, _ := strings.Cut(after, " rules,")
	n := slices.Index(ruleCountWords[:], word)
	return n, n > 0
}

// agreements are the three agreements a scope set reads, by the count of their rules.
var agreements = map[string]string{
	"nine rules":  defaultInstructions,
	"eight rules": agreement(false, true),
	"seven rules": agreement(false, false),
}

func TestAgreementIsNineRulesInOrder(t *testing.T) {
	text := defaultInstructions
	assert.True(t, opensWithCount(text, 9), "the opening names nine rules")
	place, ok := inOrder(text, ruleOpenings)
	assert.True(t, ok, "rule %d is not at its place", place)
	assert.True(t, strings.HasSuffix(text, "\n\n"+agreementClosing), "the closing line stands last")

	// Plain where a client shows plain text: no table, no heading, no link.
	for _, markup := range []string{"#", "|", "]("} {
		assert.NotContains(t, text, markup)
	}
}

// TestAgreementWithoutTheTaskTools: the eight rules, numbered as eight, and no task's name.
func TestAgreementWithoutTheTaskTools(t *testing.T) {
	text := agreement(false, true)
	assert.True(t, opensWithCount(text, 8), "the opening names eight rules")
	place, ok := inOrder(text, []string{ruleOpenings[0], ruleOpenings[1], ruleOpenings[3], ruleOpenings[4], ruleOpenings[5], ruleOpenings[6], ruleOpenings[7], ruleOpenings[8]})
	assert.True(t, ok, "rule %d is not at its place", place)
	assert.NotContains(t, text, "task_")
	assert.NotContains(t, text, "\n\n9. ")
}

// TestAgreementWithoutTheStore: a read token has no memory_store — the seven rules that name no tool
// it lacks, numbered as seven; the two rules of a fact and the batch stand, for they name no tool it lacks.
func TestAgreementWithoutTheStore(t *testing.T) {
	text := agreement(false, false)
	assert.True(t, opensWithCount(text, 7), "the opening names seven rules")
	place, ok := inOrder(text, []string{ruleOpenings[0], ruleOpenings[1], ruleOpenings[4], ruleOpenings[5], ruleOpenings[6], ruleOpenings[7], ruleOpenings[8]})
	assert.True(t, ok, "rule %d is not at its place", place)
	assert.NotContains(t, text, "task_")
	assert.NotContains(t, text, toolMemoryStore)
	assert.NotContains(t, text, "\n\n8. ")
}

// TestAgreementCountsItsRules: the opening names as many rules as the text numbers — on the three
// agreements, and on the instructions of every group set and scope profile.
func TestAgreementCountsItsRules(t *testing.T) {
	for name, text := range agreements {
		n, ok := openingCount(text)
		require.True(t, ok, "%s: the opening names a count", name)
		assert.Equal(t, n, len(numbered.FindAllStringSubmatch(text, -1)), "%s: one number a rule", name)
	}
	for _, set := range groupSets {
		for _, p := range scopeProfiles {
			_, instructions := listedTools(t, p.token(), set.groups)
			n, ok := openingCount(instructions)
			require.True(t, ok, "%s/%s: the opening names a count", set.name, p.name)
			assert.Equal(t, n, len(numbered.FindAllStringSubmatch(instructions, -1)), "%s/%s: one number a rule", set.name, p.name)
		}
	}
}

func TestAgreementCeiling(t *testing.T) {
	for name, text := range agreements {
		assert.LessOrEqual(t, len(text), maxInstructionsChars, "%s: the text enters every client's context", name)
	}
}

// TestAgreementNamesNoToolOutsideTheCatalog: on every group set and scope profile, a rule that
// names a tool stands in the instructions exactly when tools/list has the tool, and every tool
// the instructions name is one the token has. The rules that name no tool a set lacks stand in
// every set: read whole what matters and the batch (memory_get, which every set has), one fact to
// one document and the source named.
func TestAgreementNamesNoToolOutsideTheCatalog(t *testing.T) {
	for _, set := range groupSets {
		for _, p := range scopeProfiles {
			t.Run(set.name+"/"+p.name, func(t *testing.T) {
				tools, instructions := listedTools(t, p.token(), set.groups)
				var names []string
				for _, tool := range tools.Tools {
					names = append(names, tool.Name)
				}
				for named, rule := range map[string]string{toolTaskCreate: ruleTask, toolMemoryStore: ruleStore, toolMemoryGet: ruleReadWhole} {
					if slices.Contains(names, named) {
						assert.Contains(t, instructions, rule, "a set with %s reads the rule that names it", named)
					} else {
						assert.NotContains(t, instructions, rule, "a set without %s reads no rule that names it", named)
					}
				}
				for _, rule := range []string{ruleOneFact, ruleSource, ruleBatch} {
					assert.Contains(t, instructions, rule, "a rule that names no tool the set lacks stands in every set")
				}
				for _, named := range namedTool.FindAllStringSubmatch(instructions, -1) {
					assert.Contains(t, names, named[1], "the instructions name %s: the token has it", named[1])
				}
			})
		}
	}
}

// TestInstructionsFileStandsAfterTheAgreement: the house's text follows the agreement, one blank
// line between — never in its place.
func TestInstructionsFileStandsAfterTheAgreement(t *testing.T) {
	house := "The house's own rule: a path begins with the project's name."
	i := slices.IndexFunc(scopeProfiles, func(p scopeProfile) bool { return p.name == "read" })
	require.GreaterOrEqual(t, i, 0, "the read profile")
	tok := scopeProfiles[i].token()
	_, alone := listedTools(t, tok, []string{groupMemory})
	srv := New(nil, &Options{Version: testVersion, Instructions: house, Groups: []string{groupMemory}})
	_, after := servedTools(t, srv, tok)
	assert.Equal(t, alone+"\n\n"+house, after, "the agreement, one blank line, the file's text")
	assert.True(t, strings.HasPrefix(after, alone), "the file stands after the agreement, never in its place")
}
