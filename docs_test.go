package capsa

import (
	"os"
	"regexp"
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

// suiteCommand is a line of a run script that runs go test: the suite's line wherever in the line the
// command stands — a one-line run's, behind the assignments a command opens with, after another
// command's `&&`, `;` or `|`, after a then — with its packages and flags in any order. A word that is
// not a command's start before it, an echo's quoted text or a step's name, is no go test line. The
// fuzz job's line is one too: it is told apart by its -fuzz where the lines are read.
var suiteCommand = regexp.MustCompile(`(?:^|[;&|({]|\b(?:then|do|else)\b)\s*(?:run:\s*)?(?:[A-Za-z_][A-Za-z0-9_]*=\S*\s+)*go test(?:\s|$)`)

// The page says the suite's timeout where it names the jobs that run go test, and the numbers are the
// workflow's own: the `-timeout` of each of a job's go test lines of the suite, and the ceiling of the
// `test` job. A number moved in the workflow without its sentence in the page is red here, and so is
// a go test line of the suite left with the default's timeout — a number nobody chose.
func TestContributingNamesTheTimeoutsOfCI(t *testing.T) {
	const page = "CONTRIBUTING.md"
	const workflow = ".github/workflows/ci.yml"
	const third = "3. CI (" // how the third point of "## Pull requests" begins

	raw, err := os.ReadFile(workflow)
	require.NoError(t, err)
	type job struct {
		goTests []string // the -timeout of each of its go test lines of the suite, in the workflow's order
		ceiling string   // its own timeout-minutes
	}
	// The workflow's lines, a command wrapped by a backslash joined into the line it began, which keeps its number.
	type row struct {
		n    int
		text string
	}
	var rows []row
	for n, text := range strings.Split(string(raw), "\n") {
		if last := len(rows) - 1; last >= 0 && strings.HasSuffix(rows[last].text, "\\") {
			rows[last].text = strings.TrimSuffix(rows[last].text, "\\") + " " + strings.TrimSpace(text)
			continue
		}
		rows = append(rows, row{n + 1, text})
	}
	jobs := map[string]*job{}
	var current *job
	inJobs := false
	for _, r := range rows {
		line := r.text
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
		if indent == 2 {
			key, _, _ := strings.Cut(trimmed, ":")
			current = &job{}
			jobs[key] = current
		}
		if current == nil {
			continue
		}
		if indent == 4 && strings.HasPrefix(trimmed, "timeout-minutes:") {
			current.ceiling = strings.TrimSpace(strings.TrimPrefix(trimmed, "timeout-minutes:"))
		}
		// A line that runs go test: the fuzz line names -fuzztime and is not a line of the suite.
		if suiteCommand.MatchString(trimmed) && !strings.Contains(trimmed, "-fuzz") {
			_, after, found := strings.Cut(trimmed, "-timeout ")
			require.True(t, found, "%s:%d: a go test line of the suite names its -timeout: %q", workflow, r.n, line)
			timeout, _, _ := strings.Cut(after, " ")
			current.goTests = append(current.goTests, timeout)
		}
	}
	require.NotNil(t, jobs["test"], "%s holds no job test", workflow)
	require.NotEmpty(t, jobs["test"].goTests, "%s: the job test runs no go test line of the suite", workflow)

	raw, err = os.ReadFile(page)
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, third) })
	require.NotEqual(t, -1, start, "%s: the third point of the pull requests does not begin with %q", page, third)

	// A job's bullet in the point: its wrapped lines joined, by the job's key in its first backticks.
	bullets := map[string]string{}
	var key string
	for n := start + 1; n < len(lines) && !strings.HasPrefix(lines[n], "4. "); n++ {
		line := strings.TrimSpace(lines[n])
		if rest, found := strings.CutPrefix(line, "- `"); found {
			key, _, _ = strings.Cut(rest, "`")
			line = strings.TrimSpace(strings.TrimPrefix(line, "- `"+key+"`"))
		}
		if key != "" {
			bullets[key] += " " + line
		}
	}
	// The flag as a word: inside the code span of the whole go test line, or in one of its own.
	names := func(bullet, token string) bool {
		i := strings.Index(bullet, token)
		return i >= 0 && (i+len(token) == len(bullet) || strings.ContainsAny(bullet[i+len(token):i+len(token)+1], "` ,;)"))
	}
	for name, j := range jobs {
		for _, timeout := range j.goTests {
			assert.True(t, names(bullets[name], "-timeout "+timeout),
				"%s: the bullet of the job %q names the -timeout %s of its go test lines in %s", page, name, timeout, workflow)
		}
		if name == "test" {
			assert.True(t, names(bullets[name], "timeout-minutes: "+j.ceiling),
				"%s: the bullet of the job %q names the ceiling of the job in %s", page, name, workflow)
		}
	}
}
