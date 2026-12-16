package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The manifest of a read-only bundle: the policy alone, no mapping.
const fixtureReadOnly = "x-capsa-write: read_only\n"

// readOnlySvc is a bundle imported read-only — a note and an open task — its directory, and a token that may write.
func readOnlySvc(t *testing.T) (svc *Service, root string, tok *store.Token) {
	t.Helper()
	svc, root = manifestSvc(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tasks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "tasks", "t.md"),
		[]byte("---\ntype: Task\ntitle: T\nstatus: open\n---\ndo it\n"), 0o600))
	_, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, fixtureReadOnly), "kb", ImportOptions{})
	require.NoError(t, err)
	return svc, root, token(t, svc, store.ScopeWrite)
}

// A read-only bundle is written by the import alone. Every write of the service is refused with the
// policy, the refusal is a forbidden one (403 on the admin API), and the feed holds no row of it.
func TestAReadOnlyBundleIsWrittenByTheImportAlone(t *testing.T) {
	svc, _, tok := readOnlySvc(t)
	head, err := svc.Changes(t.Context(), tok, nil, "kb", 0)
	require.NoError(t, err)

	calls := map[string]func() error{
		"put": func() error {
			_, _, err := svc.PutConcept(t.Context(), tok, "kb", "notes/new", playbookFile())
			return err
		},
		"edit": func() error {
			_, _, err := svc.EditConcept(t.Context(), tok, "kb", "notes/kept", &Edit{Section: "Kept", Content: "Changed."})
			return err
		},
		"deprecate":  func() error { _, err := svc.DeprecateConcept(t.Context(), tok, "kb", "notes/kept", ""); return err },
		"delete":     func() error { return svc.TrashConcept(t.Context(), tok, "kb", "notes/kept") },
		"restore":    func() error { _, err := svc.RestoreConcept(t.Context(), tok, "kb", "notes/kept"); return err },
		"task":       func() error { _, err := svc.TaskCreate(t.Context(), tok, "kb", TaskInput{Title: "made"}); return err },
		"claim":      func() error { _, err := svc.ClaimTask(t.Context(), tok, "kb", "tasks/t", ""); return err },
		"claim next": func() error { _, err := svc.ClaimNextTask(t.Context(), tok, "kb", "", ""); return err },
		"task note":  func() error { _, err := svc.NoteTask(t.Context(), tok, "kb", "tasks/t", "a note"); return err },
		"lint fix":   func() error { _, _, err := svc.FixBundle(t.Context(), tok, "kb", true); return err },
		"file": func() error {
			_, err := svc.PutFile(t.Context(), tok, "kb", "notes/new.txt", "", "text/plain", 6, strings.NewReader("a note"))
			return err
		},
	}
	for name, call := range calls {
		err := call()
		require.ErrorIs(t, err, ErrReadOnly, "%s", name)
		assert.ErrorIs(t, err, ErrForbidden, "%s: 403 on the admin API", name)
		assert.Contains(t, err.Error(), "capsa import", "%s: the way is named", name)
	}

	page, err := svc.Changes(t.Context(), tok, &head.Next, "kb", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Changes, "a refusal writes no row")
	c, err := svc.GetConcept(t.Context(), tok, "kb", "notes/kept")
	require.NoError(t, err)
	assert.Equal(t, 1, c.Version, "the note stands as imported")
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	task, err := svc.repo.GetConcept(t.Context(), b.ID, "tasks/t")
	require.NoError(t, err)
	_, has, err := svc.repo.GetTaskLease(t.Context(), task.ID)
	require.NoError(t, err)
	assert.False(t, has, "no lease is left by the refused claim")
}

// A bundle that no import gave a manifest is writable: a write through MCP into it stands.
func TestABundleWithoutAManifestIsWritable(t *testing.T) {
	svc, root := manifestSvc(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, ""), "kb", ImportOptions{})
	require.NoError(t, err)
	tok := token(t, svc, store.ScopeWrite)

	_, _, err = svc.PutConcept(t.Context(), tok, "kb", "notes/new", playbookFile())
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), tok, "kb", TaskInput{Title: "made"})
	require.NoError(t, err)
	notes, err := svc.ListTaskNotes(t.Context(), tok, "kb", "tasks/made", TaskNotesInput{})
	require.NoError(t, err)
	assert.Empty(t, notes)
}

// The policy is the last import's manifest: a file that takes the key away makes the bundle writable again.
func TestThePolicyIsTheLastImportS(t *testing.T) {
	svc, root, tok := readOnlySvc(t)
	_, _, err := svc.PutConcept(t.Context(), tok, "kb", "notes/new", playbookFile())
	require.ErrorIs(t, err, ErrReadOnly)

	_, err = svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, ""), "kb", ImportOptions{}) // the same files, a manifest that says nothing
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, "kb", "notes/new", playbookFile())
	require.NoError(t, err)
}

// playbookFile is a concept no lint rule has a fix for.
func playbookFile() string {
	return "---\ntype: Playbook\ntitle: P\ndescription: A playbook.\n---\n# P\n\nText.\n"
}
