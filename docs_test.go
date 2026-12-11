package capsa

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The rule of AGENTS.md §5: storage is described by its protection, never by the
// absence of a key. A document that mentions storage says how the data is
// protected, with a link to docs/hardening.md, or says nothing; these are the
// words that say storage is kept unprotected instead.
func TestDocumentsDescribeStorageByItsProtection(t *testing.T) {
	const words = "plaintext|in the clear|unencrypted|not encrypted"
	for _, tc := range []struct {
		file string
	}{
		{"README.md"},
		{"SECURITY.md"},
		{"docs/hardening.md"},
		{"docs/postgresql.md"},
		{"llms-install.md"},
		{"llms.txt"},
		{"skills/capsa-setup/SKILL.md"},
		{"site/index.html"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			require.NoError(t, err)
			for n, line := range strings.Split(string(raw), "\n") {
				lower := strings.ToLower(line)
				for word := range strings.SplitSeq(words, "|") {
					if strings.Contains(lower, word) {
						t.Errorf("%s:%d: the word %q says the store is kept unprotected; storage is described by its protection, never by the absence of a key: a document that mentions storage says how the data is protected, with a link to docs/hardening.md, or says nothing", tc.file, n+1, word)
					}
				}
			}
		})
	}
}
