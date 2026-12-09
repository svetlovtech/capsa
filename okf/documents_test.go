package okf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The documents count what changes: the count of the linter's rules is read from the registry, and each phrase of
// the README and the setup skill is named as its document writes it, with the number left out. A document that is not
// the registry's own page (lint.md) names `capsa lint --rules` instead of a count.
func TestDocumentsCountTheRules(t *testing.T) {
	rules := len(Rules())
	for _, d := range []struct {
		path    string
		phrases []string
	}{
		{"README.md", []string{
			"a linter of %d rules.",
			"# %d rules against OKF v0.3; an error means not conformant",
			"capsa's hygiene: %d rules, an error being non-conformance only",
		}},
		{"skills/capsa-setup/SKILL.md", []string{
			"— %d rules against OKF v0.3; an error means not conformant, a",
		}},
	} {
		raw, err := os.ReadFile(filepath.Join("..", d.path))
		require.NoError(t, err)
		for _, phrase := range d.phrases {
			said := fmt.Sprintf(phrase, rules)
			require.True(t, strings.Contains(string(raw), said),
				"%s no longer says %q: move the phrase there or here", d.path, said)
		}
	}
}
