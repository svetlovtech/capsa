package capsa

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

// The page a contributor reads first names every job of the CI workflow, under the key the
// workflow holds it by, in the third point of its pull requests — and names no job the
// workflow does not have: a job added to the workflow without its line in the page is red
// here, and a job removed leaves a line that is red.
func TestContributingNamesTheJobsOfCI(t *testing.T) {
	const page = "CONTRIBUTING.md"
	const workflow = ".github/workflows/ci.yml"
	const third = "3. CI (" // how the third point of "## Pull requests" begins

	raw, err := os.ReadFile(workflow)
	require.NoError(t, err)
	// A job's key stands under `jobs:` alone, at two spaces; the keys of its steps stand deeper.
	var jobs []string
	inJobs := false
	for n, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "jobs:" {
			inJobs = true
			continue
		}
		if !inJobs || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			inJobs = false // a key of the workflow itself: the jobs are over
			continue
		}
		if indent != 2 {
			continue
		}
		key, _, found := strings.Cut(trimmed, ":")
		require.True(t, found, "%s:%d: a line under jobs: that names no job: %q", workflow, n+1, line)
		jobs = append(jobs, key)
	}
	require.NotEmpty(t, jobs, "%s holds no job", workflow)

	raw, err = os.ReadFile(page)
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, third) })
	require.NotEqual(t, -1, start, "%s: the third point of the pull requests does not begin with %q", page, third)

	// A job's line in the point is a bullet whose first word is the job's key in backticks.
	var named []string
	var stands []int // the line each stands on
	for n := start + 1; n < len(lines) && !strings.HasPrefix(lines[n], "4. "); n++ {
		line := strings.TrimSpace(lines[n])
		if !strings.HasPrefix(line, "- `") {
			continue
		}
		key, _, found := strings.Cut(strings.TrimPrefix(line, "- `"), "`")
		require.True(t, found, "%s:%d: a bullet of the third point opens a key in backticks and never closes it", page, n+1)
		named = append(named, key)
		stands = append(stands, n+1)
	}
	require.NotEmpty(t, named, "%s: the third point of the pull requests names no job in backticks", page)
	for _, job := range jobs {
		assert.True(t, slices.Contains(named, job), "%s: the third point of the pull requests does not name the job %q of %s", page, job, workflow)
	}
	for i, key := range named {
		assert.True(t, slices.Contains(jobs, key), "%s:%d: %q is not a job of %s", page, stands[i], key, workflow)
	}
}
