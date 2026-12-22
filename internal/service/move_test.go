package service

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The files of a move: the one to rename, a neighbour it names, two documents in other directories that name it, and a
// task that depends on it, and the concept the moved one is superseded by.
const (
	moveRetiredFile = "---\ntype: Note\ntitle: Retired\n---\nretired\n"
	moveRestoreFile = "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\nsuperseded_by: ../old/retired\n---\n# Restore\n\n" +
		"See [backup](./backup.md), [nightly](./backup.md#nightly), [root](/runbooks/backup.md), [site](https://example.com/x) and ![logo](logo.png).\n\n[ref]: backup.md\n"
	moveBackupFile = "---\ntype: Note\ntitle: Backup\n---\nbackup\n"
	moveLinkerFile = "---\ntype: Note\ntitle: Linker\n---\n[restore](../runbooks/restore.md)\n"
	moveDeepFile   = "---\ntype: Note\ntitle: Deep\n---\nSee [restore](../../runbooks/restore.md) and [abs](/runbooks/restore.md).\n"
	moveTaskFile   = "---\ntype: Task\ntitle: A task\nstatus: open\nx-capsa-depends-on:\n  - runbooks/restore\n---\nDo it.\n"
	moveMovedFile  = "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\nsuperseded_by: ../../old/retired\n---\n# Restore\n\n" +
		"See [backup](../backup.md), [nightly](../backup.md#nightly), [root](/runbooks/backup.md), [site](https://example.com/x) and ![logo](logo.png).\n\n[ref]: ../backup.md\n"
	// fromPath and toPath are the two paths of the move the tests make.
	fromPath = "runbooks/restore"
	toPath   = "runbooks/disaster/restore"
)

var renameFiles = map[string]string{
	"runbooks/backup": moveBackupFile, "old/retired": moveRetiredFile, fromPath: moveRestoreFile, "notes/linker": moveLinkerFile, "a/b/deep": moveDeepFile, "tasks/t": moveTaskFile,
}

// seedRename stores the files of a move.
func seedRename(t *testing.T, svc *Service, tok *store.Token, slug string) {
	t.Helper()
	for _, p := range []string{"runbooks/backup", "old/retired", fromPath, "notes/linker", "a/b/deep", "tasks/t"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, p, renameFiles[p])
		require.NoError(t, err)
	}
}

// A move across directories: the file is written at the new path with its own relative links and superseded_by made true
// from there, every document that named the old path is written to name the new one — each its own version and audit
// row — and the old path is in the trash. The move's own row says what was done.
func TestMoveConcept(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedRename(t, svc, writer, f.slug)
	before := len(auditEntries(t, repo))
	lintBefore := lintSignatures(t, svc, writer, f.slug)

	res, err := svc.MoveConcept(t.Context(), writer, f.slug, fromPath, toPath, ExpectVersion(1))
	require.NoError(t, err)
	assert.Equal(t, &MoveResult{Bundle: f.slug, From: fromPath, To: toPath, Version: 1, Relinked: 3, Content: moveMovedFile}, res)

	moved := mustGet(t, svc, writer, f.slug, toPath)
	assert.Equal(t, moveMovedFile, moved.Content, "the moved file: every byte as it was, its own relative targets from the new directory")
	assert.Equal(t, 1, moved.Version)
	assert.Equal(t, "---\ntype: Note\ntitle: Linker\n---\n[restore](../runbooks/disaster/restore.md)\n", mustGet(t, svc, writer, f.slug, "notes/linker").Content)
	assert.Equal(t, "---\ntype: Note\ntitle: Deep\n---\nSee [restore](../../runbooks/disaster/restore.md) and [abs](/runbooks/disaster/restore.md).\n",
		mustGet(t, svc, writer, f.slug, "a/b/deep").Content)
	// The task: its dependency names the new path, its body is as it was.
	assert.Equal(t, "---\ntype: Task\ntitle: A task\nstatus: open\nx-capsa-depends-on:\n  - runbooks/disaster/restore\n---\nDo it.\n",
		mustGet(t, svc, writer, f.slug, "tasks/t").Content)
	for _, p := range []string{"notes/linker", "a/b/deep", "tasks/t"} {
		assert.Equal(t, 2, mustGet(t, svc, writer, f.slug, p).Version, p)
		e := mustAudit(t, repo, "concept.move", p)
		assert.Equal(t, fromPath, mustKey(t, e.Detail, "from"), p)
		assert.Equal(t, toPath, mustKey(t, e.Detail, "to"), p)
	}

	// The move's own row is the newest of the new path: what was done, and that all of it was.
	summary := mustAudit(t, repo, "concept.move", toPath)
	assert.Equal(t, fromPath, mustKey(t, summary.Detail, "from"))
	assert.Equal(t, toPath, mustKey(t, summary.Detail, "to"))
	assert.EqualValues(t, 3, mustKey(t, summary.Detail, "relinked"))
	assert.Equal(t, true, mustKey(t, summary.Detail, "complete"), "the run completed")
	// Five rows: the new path, the three linkers and the move's own; the old path's is the delete's.
	assert.Len(t, auditEntries(t, repo), before+6)
	assert.Equal(t, toPath, mustKey(t, mustAudit(t, repo, "concept.delete", fromPath).Detail, "moved_to"))
	assert.True(t, slices.Contains(store.ChangeKinds(), store.ActionConceptMove), "the feed shows a move")

	// The old path answers as an unknown one and stands in the trash, restorable; the new one has the edges.
	_, err = svc.GetConcept(t.Context(), writer, f.slug, fromPath)
	assert.ErrorIs(t, err, store.ErrNotFound)
	page, err := svc.ListTrash(t.Context(), writer, f.slug, store.TrashCursor{}, 10)
	require.NoError(t, err)
	require.Len(t, page.Concepts, 1)
	assert.Equal(t, fromPath, page.Concepts[0].Path)
	nb, err := repo.ListNeighbors(t.Context(), f.id(t, toPath))
	require.NoError(t, err)
	paths := make([]string, 0, len(nb))
	for _, n := range nb {
		paths = append(paths, n.Path)
	}
	slices.Sort(paths)
	assert.Equal(t, []string{"a/b/deep", "notes/linker", "old/retired", "runbooks/backup", "tasks/t"}, paths)

	// The move breaks no link and mends none: the linter finds what it found before, at the same lines of the same files.
	assert.ElementsMatch(t, lintBefore, lintSignatures(t, svc, writer, f.slug))
	back, err := svc.RestoreConcept(t.Context(), writer, f.slug, fromPath)
	require.NoError(t, err)
	assert.Equal(t, moveRestoreFile, back.Content, "the old path comes back as it was")
}

// A move inside one directory changes no target of the moved file.
func TestMoveConceptInsideOneDirectory(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	seedRename(t, svc, writer, f.slug)
	res, err := svc.MoveConcept(t.Context(), writer, f.slug, fromPath, "runbooks/renamed")
	require.NoError(t, err)
	assert.Equal(t, 3, res.Relinked)
	assert.Equal(t, moveRestoreFile, mustGet(t, svc, writer, f.slug, "runbooks/renamed").Content)
	assert.Equal(t, "---\ntype: Note\ntitle: Linker\n---\n[restore](../runbooks/renamed.md)\n", mustGet(t, svc, writer, f.slug, "notes/linker").Content)
}

// Every refusal writes nothing.
func TestMoveConceptRefused(t *testing.T) {
	cases := []struct {
		name, from, to string
		opts           []WriteOption
		// token answers the token of the call; nil is the writer's.
		token func(*testing.T, *Service, *store.Token) *store.Token
		want  error
	}{
		{name: "the target stands with another content", from: fromPath, to: "notes/linker", want: ErrVersionConflict},
		{name: "the same path twice", from: fromPath, to: fromPath + ".md", want: ErrInvalidMove},
		{name: "a task is not moved", from: "tasks/t", to: "tasks/t2", want: ErrInvalidMove},
		{name: "the old path is not there", from: "runbooks/none", to: "runbooks/x", want: store.ErrNotFound},
		{name: "the version moved", from: fromPath, to: toPath, opts: []WriteOption{ExpectVersion(2)}, want: ErrVersionConflict},
		{name: "the version makes no sense", from: fromPath, to: toPath, opts: []WriteOption{MustNotExist()}, want: ErrInvalidVersion},
		{name: "a path that is not a concept's", from: fromPath, to: "../out", want: ErrInvalidPath},
		{name: "a token without write", from: fromPath, to: toPath, want: ErrForbidden,
			token: tokenWithoutWrite},
		{name: "a bundle the token may not touch", from: fromPath, to: toPath, want: ErrNoBundle, token: tokenOfAnotherBase},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			seedRename(t, svc, writer, f.slug)
			tok := writer
			if tc.token != nil {
				tok = tc.token(t, svc, writer)
			}
			rows := len(auditEntries(t, repo))
			res, err := svc.MoveConcept(t.Context(), tok, f.slug, tc.from, tc.to, tc.opts...)
			require.ErrorIs(t, err, tc.want)
			assert.Nil(t, res)
			assert.Len(t, auditEntries(t, repo), rows, "no row was written")
			assert.Equal(t, moveRestoreFile, mustGet(t, svc, writer, f.slug, fromPath).Content)
			_, err = svc.GetConcept(t.Context(), writer, f.slug, toPath)
			assert.ErrorIs(t, err, store.ErrNotFound, "the new path was not written")
		})
	}
}

// tokenWithoutWrite is a token that reads alone.
func tokenWithoutWrite(t *testing.T, svc *Service, _ *store.Token) *store.Token {
	t.Helper()
	return token(t, svc, store.ScopeRead)
}

// tokenOfAnotherBase is a writer given one base that is not the fixture's.
func tokenOfAnotherBase(t *testing.T, svc *Service, _ *store.Token) *store.Token {
	t.Helper()
	_, tok, err := svc.tokens.CreateToken(t.Context(), "agent", "move-other-base", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	tok.BundleIDs = []string{"another-base"}
	return tok
}

// staleLinkers reads the linkers a version behind: a write under the move, between its read and its write.
type staleLinkers struct{ store.Store }

func (s staleLinkers) LinkersTo(ctx context.Context, conceptID int64) ([]store.Inbound, error) {
	rows, err := s.Store.LinkersTo(ctx, conceptID)
	for i := range rows {
		rows[i].Version++
	}
	return rows, err
}

// A run that stops after it changed something — a linker's write refused by a version moved under it — leaves its row
// complete false, the new path standing and the old path answering; the same call again takes the move up and ends it.
func TestMoveConceptStoppedThenTakenUp(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedRename(t, svc, writer, f.slug)
	stale := New(staleLinkers{f.repo}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})

	_, err := stale.MoveConcept(t.Context(), writer, f.slug, fromPath, toPath)
	require.ErrorIs(t, err, ErrVersionConflict)
	assert.Contains(t, err.Error(), "relink", "the refusal names the step and the document, never a content")
	// The old path answers, the new one stands with what the move writes, no document was rewritten yet.
	assert.Equal(t, moveRestoreFile, mustGet(t, svc, writer, f.slug, fromPath).Content)
	assert.Equal(t, moveMovedFile, mustGet(t, svc, writer, f.slug, toPath).Content)
	assert.Equal(t, moveLinkerFile, mustGet(t, svc, writer, f.slug, "notes/linker").Content)
	row := mustAudit(t, repo, "concept.move", toPath)
	assert.Equal(t, false, mustKey(t, row.Detail, "complete"))
	assert.EqualValues(t, 0, mustKey(t, row.Detail, "relinked"))

	// The same call again: the target standing is the move's own, and the move ends.
	res, err := svc.MoveConcept(t.Context(), writer, f.slug, fromPath, toPath, ExpectVersion(1))
	require.NoError(t, err)
	assert.Equal(t, &MoveResult{Bundle: f.slug, From: fromPath, To: toPath, Version: 1, Relinked: 3, Content: moveMovedFile}, res)
	_, err = svc.GetConcept(t.Context(), writer, f.slug, fromPath)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.Equal(t, true, mustKey(t, mustAudit(t, repo, "concept.move", toPath).Detail, "complete"))
}

// A succession that named the old path is carried with the links.
func TestMoveConceptCarriesASuccession(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedRename(t, svc, writer, f.slug)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/old",
		"---\ntype: Note\ntitle: Old\nstatus: deprecated\nsuperseded_by: /runbooks/restore.md\n---\nold\n")
	require.NoError(t, err)
	rows := len(auditEntries(t, repo))
	res, err := svc.MoveConcept(t.Context(), writer, f.slug, fromPath, toPath)
	require.NoError(t, err)
	assert.Equal(t, 4, res.Relinked)
	content := mustGet(t, svc, writer, f.slug, "notes/old").Content
	assert.Contains(t, content, "superseded_by: /"+toPath+".md\n")
	assert.True(t, strings.HasPrefix(content, "---\ntype: Note\ntitle: Old\nstatus: deprecated\nsuperseded_by: /runbooks/disaster/restore.md\n---\nold\n"), "the line alone changed")
	// Seven rows: the new path, four linkers, the delete and the move's own.
	assert.Len(t, auditEntries(t, repo), rows+7)
}

// lintSignatures is what the linter finds in the bundle without the paths and the sentences — a sentence quotes the
// path a move renames: a rule and its line, for every file, as a multiset.
func lintSignatures(t *testing.T, svc *Service, tok *store.Token, slug string) []string {
	t.Helper()
	report, err := svc.LintBundle(t.Context(), tok, slug, okf.LintOptions{})
	require.NoError(t, err)
	out := make([]string, 0, len(report.Findings))
	for _, f := range report.Findings {
		out = append(out, f.Rule+" "+strconv.Itoa(f.Line))
	}
	return out
}
