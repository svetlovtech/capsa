package okf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The documents count what changes. The README and the setup skill say how
// many rules the linter has, and a number written by hand drifts: the README
// said 47 in one place and 50 in another against the registry's 51 (read
// 2026-12-08). The count is read from the registry and each phrase is named as
// its document writes it, with the number left out: a rewrite that moves a
// phrase fails the test, and never the reader. A document that is not the
// registry's own page (lint.md) names `capsa lint --rules` instead of a count.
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
