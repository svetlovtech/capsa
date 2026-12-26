package capsa

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A page's own list is the truth of the number its lead gives. AGENTS.md says
// how many facts stand under §0, and the list under it is counted: a fact
// added with its number and not with the lead's word fails here. Files alone:
// no server, no configuration.
var (
	// agentsFactsLead is the section of AGENTS.md the facts open, and the
	// heading that closes it.
	agentsFactsOpen  = "## 0. Before you start\n"
	agentsFactsClose = "\n## 1. "

	// agentsFact is an item of the list: its number, a dot, a space.
	agentsFact = regexp.MustCompile(`^\s*(\d+)\. `)

	// agentsFactsSaid is the lead as the page writes it, a number in words
	// standing where the list's count belongs.
	agentsFactsSaid = " facts about the model that code and docs must agree on:"
)

// smallNumber is n as a page writes it: six, nine — a count past twenty is
// written with its digits.
func smallNumber(n int) string {
	words := []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
		"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}
	if n < 1 || n > len(words)-1 {
		return strconv.Itoa(n)
	}
	return words[n]
}

// TestAgentsCountsItsOwnFacts holds the number AGENTS.md's lead gives of its
// facts to the list under it, numbered from one without a gap.
func TestAgentsCountsItsOwnFacts(t *testing.T) {
	raw, err := os.ReadFile("AGENTS.md")
	require.NoError(t, err)
	_, section, found := strings.Cut(string(raw), agentsFactsOpen)
	require.True(t, found, "AGENTS.md: the heading %q", agentsFactsOpen)
	section, _, found = strings.Cut(section, agentsFactsClose)
	require.True(t, found, "AGENTS.md: the heading that closes the facts")

	count, lead := 0, ""
	for line := range strings.SplitSeq(section, "\n") {
		if m := agentsFact.FindStringSubmatch(line); m != nil {
			count++
			require.Equal(t, strconv.Itoa(count), m[1], "AGENTS.md: the facts are numbered from one, without a gap")
		}
		if strings.HasSuffix(line, agentsFactsSaid) {
			lead = line
		}
	}
	require.NotEmpty(t, lead, "AGENTS.md: no line ends with %q", agentsFactsSaid)
	require.Equal(t, fmt.Sprintf("- %s%s", strings.ToUpper(smallNumber(count)[:1])+smallNumber(count)[1:], agentsFactsSaid), lead,
		"AGENTS.md: the lead counts the facts under it (%d numbered items)", count)
}
