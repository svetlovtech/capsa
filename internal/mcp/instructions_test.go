package mcp

// The agreement — the server's built-in instructions — as the tests hold it: its five rules by
// their opening words, the scope set's choice of the task's rule, the house's text after it.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ruleOpenings are the five rules by their opening words, in their order: the contract.
var ruleOpenings = []string{
	"**Search before you decide.**",
	"**A task is a capsa task.**",
	"**Store while you still have the context.**",
	"**capsa is the store.**",
	"**No secrets.**",
}

// ruleIndex is where a text carries a rule, numbered at its place; -1 when it does not.
func ruleIndex(text string, place int, opening string) int {
	return strings.Index(text, fmt.Sprintf("\n\n%d. %s", place, opening))
}

// namedTool is a tool's name as the instructions write it: between backticks.
var namedTool = regexp.MustCompile("`([a-z_]+)`")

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

func TestAgreementIsFiveRulesInOrder(t *testing.T) {
	text := DefaultInstructions
	assert.True(t, strings.HasPrefix(text, "capsa is the memory of this workspace. Work with it by five rules, whatever the task.\n\n1. "), "the opening names five rules")
	place, ok := inOrder(text, ruleOpenings)
	assert.True(t, ok, "rule %d is not at its place", place)
	assert.True(t, strings.HasSuffix(text, "\n\n"+agreementClosing), "the closing line stands last")

	// Plain where a client shows plain text: no table, no heading, no link.
	for _, markup := range []string{"#", "|", "]("} {
		assert.NotContains(t, text, markup)
	}
}

// TestAgreementWithoutTheTaskTools: the four rules, numbered as four, and no task's name.
func TestAgreementWithoutTheTaskTools(t *testing.T) {
	text := agreement(false, true)
	assert.True(t, strings.HasPrefix(text, "capsa is the memory of this workspace. Work with it by four rules, whatever the task.\n\n1. "), "the opening names four rules")
	place, ok := inOrder(text, []string{ruleOpenings[0], ruleOpenings[2], ruleOpenings[3], ruleOpenings[4]})
	assert.True(t, ok, "rule %d is not at its place", place)
	assert.NotContains(t, text, "task_")
	assert.NotContains(t, text, "\n\n5. ")
}

// TestAgreementWithoutTheStore: a read token has no memory_store — the three rules that name
// no tool it lacks, numbered as three.
func TestAgreementWithoutTheStore(t *testing.T) {
	text := agreement(false, false)
	assert.True(t, strings.HasPrefix(text, "capsa is the memory of this workspace. Work with it by three rules, whatever the task.\n\n1. "), "the opening names three rules")
	place, ok := inOrder(text, []string{ruleOpenings[0], ruleOpenings[3], ruleOpenings[4]})
	assert.True(t, ok, "rule %d is not at its place", place)
	assert.NotContains(t, text, "task_")
	assert.NotContains(t, text, toolMemoryStore)
	assert.NotContains(t, text, "\n\n4. ")
}

func TestAgreementCeiling(t *testing.T) {
	for name, text := range map[string]string{"five rules": DefaultInstructions, "four rules": agreement(false, true), "three rules": agreement(false, false)} {
		assert.LessOrEqual(t, len(text), maxInstructionsChars, "%s: the text enters every client's context", name)
	}
}

// TestAgreementNamesNoToolOutsideTheCatalog: on every group set and scope profile, a rule that
// names a tool stands in the instructions exactly when tools/list has the tool, and every tool
// the instructions name is one the token has.
func TestAgreementNamesNoToolOutsideTheCatalog(t *testing.T) {
	for _, set := range groupSets {
		for _, p := range scopeProfiles {
			t.Run(set.name+"/"+p.name, func(t *testing.T) {
				tools, instructions := listedTools(t, p.token(), set.groups)
				var names []string
				for _, tool := range tools.Tools {
					names = append(names, tool.Name)
				}
				for named, rule := range map[string]string{toolTaskCreate: ruleTask, toolMemoryStore: ruleStore} {
					if slices.Contains(names, named) {
						assert.Contains(t, instructions, rule, "a set with %s reads the rule that names it", named)
					} else {
						assert.NotContains(t, instructions, rule, "a set without %s reads no rule that names it", named)
					}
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
	_, alone := listedTools(t, tok, []string{GroupMemory})
	srv := New(nil, &Options{Version: testVersion, Instructions: house, Groups: []string{GroupMemory}})
	_, after := servedTools(t, srv, tok)
	assert.Equal(t, alone+"\n\n"+house, after, "the agreement, one blank line, the file's text")
	assert.True(t, strings.HasPrefix(after, alone), "the file stands after the agreement, never in its place")
}
