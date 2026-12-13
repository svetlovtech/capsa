package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// An import over HTTP runs in a private temporary directory and sets ImportOptions.HideDir: its audit
// row names no path, so the change feed and an export in step with it read the row as a local import's —
// a change of the whole bundle. A local import's row names its directory, as before.
func TestImportHidingItsDirReadsAsAWholeBundleChange(t *testing.T) {
	repo := teststore.Store(t)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	root := writeFiles(t, map[string]string{"a.md": importNote("A", "Text A.")})
	_, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, root, mustAudit(t, repo, auditBundleImport, root).Path, "a local import names its directory")

	// The window starts at the head, after a write of capsa's own: the feed names a concept in it.
	_, _, err = svc.PutConcept(t.Context(), token(t, svc, store.ScopeWrite), "kb", "a", importNote("A", "Changed in capsa."))
	require.NoError(t, err)
	since, err := svc.FeedHead(t.Context(), "kb")
	require.NoError(t, err)

	// The remote import stores a new file: a run that changed nothing writes no row, and a file capsa
	// changed alone stands, so a.md is kept.
	next := writeFiles(t, map[string]string{"a.md": importNote("A", "Text A."), "b.md": importNote("B", "Text B.")})
	const actor = "api:remote"
	_, err = svc.ImportBundleWith(t.Context(), actor, next, "kb", ImportOptions{HideDir: true})
	require.NoError(t, err)

	// The audit log holds two rows of an import: the local one naming its directory, the remote one —
	// under the token's actor — naming no path.
	audit := auditEntries(t, repo)
	var remote *store.AuditEntry
	imports := 0
	for i := range audit {
		if audit[i].Action != auditBundleImport {
			continue
		}
		imports++
		if audit[i].Actor == actor {
			remote = &audit[i]
		}
	}
	require.NotNil(t, remote, "the remote import wrote its row")
	assert.Empty(t, remote.Path, "the row never names the temporary directory")
	assert.Equal(t, 2, imports, "each import wrote one row")

	// The feed reads the row as a local import's: a change of the whole bundle, naming no concept —
	// and an export in step with the feed compares every concept after it.
	page, err := svc.Changes(t.Context(), token(t, svc, store.ScopeRead), &since, "kb", MaxChangesLimit)
	require.NoError(t, err)
	var named bool
	for _, ch := range page.Changes {
		if ch.Kind == auditBundleImport {
			named = true
			assert.Empty(t, ch.Path, "the change names no path")
		}
	}
	assert.True(t, named, "the feed holds the import's change")
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	_, whole, _, err := svc.changedSince(t.Context(), b, since)
	require.NoError(t, err)
	assert.True(t, whole, "the feed showed a change of the whole bundle")
}
