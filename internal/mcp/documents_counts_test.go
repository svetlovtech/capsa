package mcp

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// agreementRule is a rule of the agreement as it stands numbered: a line that
// opens with its number and a bold lead.
var agreementRule = regexp.MustCompile(`(?m)^\d+\. \*\*`)

// agreementRules is how many rules a scope set reads: the task's rule and the
// store's stand only where the set's catalog lists the tool it names.
func agreementRules(tasks, writing bool) int {
	return len(agreementRule.FindAllString(agreement(tasks, writing), -1))
}

// cardinal is n as a page writes a count: eight, seven, six.
func cardinal(t *testing.T, n int) string {
	t.Helper()
	word, _ := countWord(t, n)
	return word
}

// TestPagesCountTheAgreementsRules holds the rules the README and AGENTS.md say
// a client reads to the agreement's own: the count of every set, and of a
// token without the task tools, and of a read token.
func TestPagesCountTheAgreementsRules(t *testing.T) {
	phrase := fmt.Sprintf("%s rules every client reads (%s to a token without the task tools, %s to a read token)",
		cardinal(t, agreementRules(true, true)), cardinal(t, agreementRules(false, true)), cardinal(t, agreementRules(false, false)))
	for _, page := range []string{documentREADME, "AGENTS.md"} {
		require.True(t, strings.Contains(document(t, page), phrase), "%s does not say %q", page, phrase)
	}
}

// TestPagesCountTheCoreTools holds the tools the README says the core group
// narrows memory to — those every agent needs — to the table's own rows.
func TestPagesCountTheCoreTools(t *testing.T) {
	n := 0
	for _, line := range (&Server{}).toolLines() {
		if line.core {
			n++
		}
	}
	phrase := fmt.Sprintf("`core` — the %s tools every agent needs", cardinal(t, n))
	require.True(t, strings.Contains(document(t, documentREADME), phrase), "%s does not say %q", documentREADME, phrase)
}
