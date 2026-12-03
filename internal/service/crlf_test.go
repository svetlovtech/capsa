package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// onlyCRLF reports whether every line break of s is a CRLF.
func onlyCRLF(s string) bool { return strings.Count(s, "\n") == strings.Count(s, "\r\n") }

// A concept saved with CRLF line endings parses (the parser normalizes), but
// the writers that rewrite one frontmatter line read only "---\n": such a
// concept could not be deprecated, claimed, completed or fixed by the
// linter ("capsa: not a concept"). It is, and its line endings come back as
// they were written. A byte order mark goes the same way: the parser takes
// it off before the file is stored, and nothing the writers do puts it back
// or trips on it.
func TestWritersKeepCRLFLineEndings(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	root := writeFiles(t, map[string]string{
		"tasks/crlf.md": crlf("---\ntype: Task\ntitle: CRLF task\ndescription: A task saved with CRLF\nstatus: open\n---\n## Work\n\ndo it\n"),
		"howto/crlf.md": crlf("---\ntype: How-to\n---\n# How to deploy\n\nDeploy with ansible.\n"),
		"tasks/bom.md":  "\ufeff---\ntype: Task\ntitle: BOM task\ndescription: A task saved with a byte order mark\nstatus: open\n---\nwork\n",
		"howto/bom.md":  "\ufeff---\ntype: How-to\n---\n# How to deploy\n\nDeploy with docker.\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, f.slug, false, false)
	require.NoError(t, err, "CRLF and BOM files are concepts")
	assert.NotContains(t, f.get(t, "howto/bom").Content, "\ufeff", "the byte order mark is not stored")

	// Deprecate: status and superseded_by land, the body is as it was.
	for path, tail := range map[string]string{"howto/crlf": "Deploy with ansible.\r\n", "howto/bom": "Deploy with docker.\n"} {
		v, err := svc.DeprecateConcept(t.Context(), writer, f.slug, path, "howto/next")
		require.NoError(t, err, path)
		assert.Contains(t, v.Content, "status: deprecated", path)
		assert.Contains(t, v.Content, "superseded_by: /howto/next.md", path)
		assert.True(t, strings.HasSuffix(v.Content, tail), "%s: the body is as it was: %q", path, v.Content)
	}
	assert.True(t, onlyCRLF(f.get(t, "howto/crlf").Content), "every line break is still CRLF")

	// Claim and complete the tasks.
	for path, tail := range map[string]string{"tasks/crlf": "do it\r\n", "tasks/bom": "work\n"} {
		claimed, err := svc.ClaimTask(t.Context(), writer, f.slug, path, "")
		require.NoError(t, err, path)
		assert.Contains(t, claimed.Content, "status: in_progress", path)
		done, err := svc.CompleteTask(t.Context(), writer, f.slug, path, "")
		require.NoError(t, err, path)
		assert.Contains(t, done.Content, "status: done", path)
		assert.Equal(t, okf.TaskDone, done.Status)
		assert.True(t, strings.HasSuffix(done.Content, tail), "%s: the body is as it was: %q", path, done.Content)
		assert.Len(t, f.versions(t, path), 3, "%s: create, claim, complete", path)
	}
	assert.True(t, onlyCRLF(f.get(t, "tasks/crlf").Content), "every line break is still CRLF")

	// The linter's fix: a How-to without a title gets one from its heading
	// and a description from its first prose line, each with the file's own
	// line break.
	_, fixed, err := svc.FixBundle(t.Context(), writer, f.slug, true)
	require.NoError(t, err)
	require.Len(t, fixed, 2, "the two How-tos")
	for path, nl := range map[string]string{"howto/crlf": "\r\n", "howto/bom": "\n"} {
		got := f.get(t, path)
		assert.Contains(t, got.Content, nl+"title: How to deploy"+nl, path)
		assert.Contains(t, got.Content, nl+"description: Deploy with ", path)
	}
	assert.True(t, onlyCRLF(f.get(t, "howto/crlf").Content), "every line break is still CRLF")
}
