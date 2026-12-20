package service

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The files of a merge: the one kept, the one dropped — a preamble, a section the kept one has under the same heading,
// and one it lacks, with a subsection and relative links — two documents in other directories that name the dropped
// one, a succession and a task that name it, and a neighbour both name.
const (
	mergeKeepFile = "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\ntags: [runbook]\n---\n# Restore\n\n" +
		"Steps here. See [old](../notes/restore-old.md) and [backup](./backup.md).\n"
	mergeDropFile = "---\ntype: Note\ntitle: Restore old\n---\nOld intro paragraph.\n\n# Restore\n\nThe kept text stands for this one.\n\n" +
		"## Nightly\n\nAfter dark: [backup](../runbooks/backup.md), [site](https://example.com/x) and ![logo](logo.png).\n\n" +
		"# Checks\n\n- [x] one\n\n## After\n\nafter text\n"
	mergeBackupFile  = "---\ntype: Note\ntitle: Backup\n---\nbackup\n"
	mergeLinkerFile  = "---\ntype: Note\ntitle: Linker\n---\n[old](../notes/restore-old.md)\n"
	mergeDeepFile    = "---\ntype: Note\ntitle: Deep\n---\nSee [old](../../notes/restore-old.md) and [abs](/notes/restore-old.md).\n"
	mergeRetiredFile = "---\ntype: Note\ntitle: Retired\nstatus: deprecated\nsuperseded_by: ../notes/restore-old.md\n---\nretired\n"
	mergeTaskFile    = "---\ntype: Task\ntitle: A task\nstatus: open\nx-capsa-depends-on:\n  - notes/restore-old\n---\nDo it.\n"
	// mergeKeptFile is the kept file after the merge: its own section stands, the dropped preamble comes first, the
	// taken section follows byte for byte with its subsection, its relative targets from the kept directory.
	mergeKeptFile = "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\ntags: [runbook]\n---\n# Restore\n\n" +
		"Steps here. See [old](../notes/../runbooks/restore.md) and [backup](./backup.md).\n\n" +
		"Old intro paragraph.\n\n" +
		"# Checks\n\n- [x] one\n\n## After\n\nafter text\n"
	mergeDroppedFile = "---\ntype: Note\nstatus: deprecated\nsuperseded_by: /runbooks/restore.md\ntitle: Restore old\n---\nOld intro paragraph.\n\n# Restore\n\n" +
		"The kept text stands for this one.\n\n## Nightly\n\nAfter dark: [backup](../runbooks/backup.md), [site](https://example.com/x) and ![logo](logo.png).\n\n" +
		"# Checks\n\n- [x] one\n\n## After\n\nafter text\n"
	keepPath = "runbooks/restore"
	dropPath = "notes/restore-old"
)

var mergeFiles = map[string]string{
	"runbooks/backup": mergeBackupFile, "old/retired": mergeRetiredFile, keepPath: mergeKeepFile, dropPath: mergeDropFile,
	"notes/linker": mergeLinkerFile, "a/b/deep": mergeDeepFile, "tasks/t": mergeTaskFile,
}

// seedMerge stores the files of a merge in the order the tests read their versions: the linkers at 1 before the merge.
func seedMerge(t *testing.T, svc *Service, tok *store.Token, slug string) {
	t.Helper()
	for _, p := range []string{"runbooks/backup", "old/retired", "tasks/t", "notes/linker", "a/b/deep", dropPath, keepPath} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, p, mergeFiles[p])
		require.NoError(t, err)
	}
}

// A merge: the kept document takes the dropped one's blocks byte for byte — the preamble first, a relative target
// written again from the kept directory, a URL and an image as they were — and a section it already has stands, named
// in the answer; every document that named the dropped path names the kept one, each its own version and row; the
// dropped one is deprecated pointing at the kept one, out of every listing.
func TestMergeConcept(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedMerge(t, svc, writer, f.slug)
	before := len(auditEntries(t, repo))
	lintBefore := lintSignatures(t, svc, writer, f.slug)

	res, err := svc.MergeConcept(t.Context(), writer, f.slug, keepPath, dropPath, ExpectVersion(1))
	require.NoError(t, err)
	assert.Equal(t, &MergeResult{Bundle: f.slug, Keep: keepPath, Drop: dropPath, Version: 2, Sections: 2, Standing: []string{"Restore"},
		Relinked: 4, Content: mergeKeptFile}, res)

	kept := mustGet(t, svc, writer, f.slug, keepPath)
	assert.Equal(t, mergeKeptFile, kept.Content, "the kept file: its frontmatter and its section as they were, the blocks appended")
	assert.Equal(t, 2, kept.Version)
	assert.Contains(t, kept.Content, "tags: [runbook]", "the kept frontmatter is not merged")
	// Two linkers in other directories, each its own version and its own row.
	assert.Equal(t, "---\ntype: Note\ntitle: Linker\n---\n[old](../notes/../runbooks/restore.md)\n", mustGet(t, svc, writer, f.slug, "notes/linker").Content)
	assert.Equal(t, "---\ntype: Note\ntitle: Deep\n---\nSee [old](../../notes/../runbooks/restore.md) and [abs](/runbooks/restore.md).\n",
		mustGet(t, svc, writer, f.slug, "a/b/deep").Content)
	// A succession and a task's dependency that named the dropped path.
	assert.Equal(t, "---\ntype: Note\ntitle: Retired\nstatus: deprecated\nsuperseded_by: ../notes/../runbooks/restore.md\n---\nretired\n",
		mustGet(t, svc, writer, f.slug, "old/retired").Content)
	assert.Equal(t, "---\ntype: Task\ntitle: A task\nstatus: open\nx-capsa-depends-on:\n  - runbooks/restore\n---\nDo it.\n",
		mustGet(t, svc, writer, f.slug, "tasks/t").Content)
	for _, p := range []string{"notes/linker", "a/b/deep", "old/retired", "tasks/t"} {
		assert.Equal(t, 2, mustGet(t, svc, writer, f.slug, p).Version, p)
		e := mustAudit(t, repo, store.ActionConceptMove, p)
		assert.Equal(t, dropPath, mustKey(t, e.Detail, "from"), p)
		assert.Equal(t, keepPath, mustKey(t, e.Detail, "to"), p)
	}

	// The dropped path: deprecated pointing at the kept one, its body as it was, its row the deprecation's.
	dropped := mustGet(t, svc, writer, f.slug, dropPath)
	assert.Equal(t, mergeDroppedFile, dropped.Content)
	assert.Equal(t, "deprecated", dropped.Status)
	assert.Equal(t, 2, dropped.Version)
	assert.Equal(t, keepPath+".md", strings.TrimPrefix(dropped.SupersededBy, "/"))
	mustAudit(t, repo, store.ActionConceptDeprecate, dropPath)
	list, err := svc.ListConcepts(t.Context(), writer, f.slug, "", false)
	require.NoError(t, err)
	for _, c := range list {
		assert.NotEqual(t, dropPath, c.Path, "a listing of current concepts does not show the dropped one")
	}

	// The merge's own row is the newest of the kept path: what was done, and that all of it was. Identifiers and counts.
	summary := mustAudit(t, repo, store.ActionConceptMerge, keepPath)
	assert.Equal(t, keepPath, mustKey(t, summary.Detail, "keep"))
	assert.Equal(t, dropPath, mustKey(t, summary.Detail, "drop"))
	assert.EqualValues(t, 2, mustKey(t, summary.Detail, "sections"))
	assert.EqualValues(t, 4, mustKey(t, summary.Detail, "relinked"))
	assert.Equal(t, true, mustKey(t, summary.Detail, "complete"))
	// Seven rows: the kept document, four linkers, the deprecation and the merge's own.
	assert.Len(t, auditEntries(t, repo), before+7)
	assert.True(t, slices.Contains(store.ChangeKinds(), store.ActionConceptMerge), "the feed shows a merge")

	// The merge breaks no link and mends none: the linter finds what it found before, rule for rule — a line number
	// moves with the frontmatter the deprecation writes, so the rules are counted, not the lines.
	after := lintSignatures(t, svc, writer, f.slug)
	rules := func(sigs []string) []string {
		out := make([]string, 0, len(sigs))
		for _, sig := range sigs {
			out = append(out, strings.Fields(sig)[0])
		}
		slices.Sort(out)
		return out
	}
	assert.Equal(t, rules(lintBefore), rules(after))
}

// Every refusal writes nothing.
func TestMergeConceptRefused(t *testing.T) {
	cases := []struct {
		name, keep, drop string
		opts             []WriteOption
		// token answers the token of the call; nil is the writer's.
		token func(*testing.T, *Service, *store.Token) *store.Token
		want  error
	}{
		{name: "the same path twice", keep: keepPath, drop: keepPath + ".md", want: ErrInvalidMerge},
		{name: "a task is not kept", keep: "tasks/t", drop: dropPath, want: ErrInvalidMerge},
		{name: "a task is not dropped", keep: keepPath, drop: "tasks/t", want: ErrInvalidMerge},
		{name: "the kept path is not there", keep: "runbooks/none", drop: dropPath, want: store.ErrNotFound},
		{name: "the dropped path is not there", keep: keepPath, drop: "notes/none", want: store.ErrNotFound},
		{name: "the version moved", keep: keepPath, drop: dropPath, opts: []WriteOption{ExpectVersion(3)}, want: ErrVersionConflict},
		{name: "the version makes no sense", keep: keepPath, drop: dropPath, opts: []WriteOption{MustNotExist()}, want: ErrInvalidVersion},
		{name: "a path that is not a concept's", keep: keepPath, drop: "../out", want: ErrInvalidPath},
		{name: "a token without write", keep: keepPath, drop: dropPath, want: ErrForbidden, token: tokenWithoutWrite},
		{name: "a bundle the token may not touch", keep: keepPath, drop: dropPath, want: ErrNoBundle, token: tokenOfAnotherBase},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			seedMerge(t, svc, writer, f.slug)
			tok := writer
			if tc.token != nil {
				tok = tc.token(t, svc, writer)
			}
			rows := len(auditEntries(t, repo))
			res, err := svc.MergeConcept(t.Context(), tok, f.slug, tc.keep, tc.drop, tc.opts...)
			require.ErrorIs(t, err, tc.want)
			assert.Nil(t, res)
			assert.Len(t, auditEntries(t, repo), rows, "no row was written")
			assert.Equal(t, mergeKeepFile, mustGet(t, svc, writer, f.slug, keepPath).Content)
			assert.Equal(t, mergeDropFile, mustGet(t, svc, writer, f.slug, dropPath).Content)
			assert.Equal(t, mergeLinkerFile, mustGet(t, svc, writer, f.slug, "notes/linker").Content)
		})
	}
}

// A run that stops after it changed something — a linker's write refused by a version moved under it — leaves its row
// complete false, the kept document standing with the blocks and the dropped one still live; the same call again takes
// the merge up: nothing is appended twice and the blocks taken are counted once.
func TestMergeConceptStoppedThenTakenUp(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedMerge(t, svc, writer, f.slug)
	stale := New(staleLinkers{f.repo}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})

	_, err := stale.MergeConcept(t.Context(), writer, f.slug, keepPath, dropPath)
	require.ErrorIs(t, err, ErrVersionConflict)
	assert.Contains(t, err.Error(), "relink", "the refusal names the step and the document, never a content")
	assert.Equal(t, mergeKeptFile, mustGet(t, svc, writer, f.slug, keepPath).Content)
	assert.Equal(t, mergeLinkerFile, mustGet(t, svc, writer, f.slug, "notes/linker").Content, "no linker was written")
	assert.Equal(t, "Note", mustGet(t, svc, writer, f.slug, dropPath).Type, "the dropped one is not deprecated yet")
	row := mustAudit(t, repo, store.ActionConceptMerge, keepPath)
	assert.Equal(t, false, mustKey(t, row.Detail, "complete"))
	assert.EqualValues(t, 0, mustKey(t, row.Detail, "relinked"))

	// The same call again: the blocks the kept document holds are the merge's own, and the merge ends.
	res, err := svc.MergeConcept(t.Context(), writer, f.slug, keepPath, dropPath, ExpectVersion(2))
	require.NoError(t, err)
	assert.Equal(t, &MergeResult{Bundle: f.slug, Keep: keepPath, Drop: dropPath, Version: 2, Sections: 2, Standing: []string{"Restore"},
		Relinked: 4, Content: mergeKeptFile}, res, "the taken blocks are counted once, none doubled")
	kept := mustGet(t, svc, writer, f.slug, keepPath)
	assert.Equal(t, mergeKeptFile, kept.Content)
	assert.Equal(t, 2, kept.Version, "an unchanged kept document is not written again")
	assert.Equal(t, 2, mustGet(t, svc, writer, f.slug, "notes/linker").Version)
	summary := mustAudit(t, repo, store.ActionConceptMerge, keepPath)
	assert.EqualValues(t, 4, mustKey(t, summary.Detail, "relinked"))
	assert.Equal(t, true, mustKey(t, summary.Detail, "complete"))
	assert.Equal(t, "deprecated", mustGet(t, svc, writer, f.slug, dropPath).Status)
}

// A merge breaks no link: the linter's errors over the bundle after a merge are none, and the kept document's taken
// blocks resolve from the kept directory.
func TestMergeConceptLintsClean(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	seedMerge(t, svc, writer, f.slug)
	_, err := svc.MergeConcept(t.Context(), writer, f.slug, keepPath, dropPath)
	require.NoError(t, err)
	report, err := svc.LintBundle(t.Context(), writer, f.slug, okf.LintOptions{})
	require.NoError(t, err)
	for _, finding := range report.Findings {
		assert.NotEqual(t, "error", string(finding.Severity), "%s at %s:%d", finding.Rule, finding.Path, finding.Line)
	}
}

// A document under a badge that a merge changes — the kept one and a linker — is a new generation, as every write
// is: the stamp stands one second past the verification's own second, the verification stands as it was written and
// the badge drops.
func TestMergeConceptRenewsAGeneration(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	admin := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin) // a verified file is an admin's to store
	anHourAgo := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	verifiedNow := time.Now().UTC().Format(time.RFC3339Nano)
	verifiedAt, err := time.Parse(time.RFC3339Nano, verifiedNow)
	require.NoError(t, err)
	badged := func(body string) string {
		return fmt.Sprintf("---\ntype: Note\ntitle: Read\ndescription: Read by a person\ngenerated:\n  by: human:alice\n  at: %s\nverified:\n  - { by: human:bob, at: %s }\n---\n%s",
			anHourAgo, verifiedNow, body)
	}
	const linker = "notes/linker"
	changed := []string{keepPath, linker}
	files := map[string]string{keepPath: badged("# Restore\n\nSteps here.\n"), linker: badged("[old](../notes/restore-old.md)\n"), dropPath: mergeDropFile}
	for _, p := range []string{linker, dropPath, keepPath} {
		_, _, err := svc.PutConcept(t.Context(), admin, f.slug, p, files[p])
		require.NoError(t, err)
	}
	for _, p := range changed {
		assert.Equal(t, okf.TrustHumanReviewed, mustGet(t, svc, writer, f.slug, p).TrustTier, "%s: the seed is a person's word", p)
	}

	res, err := svc.MergeConcept(t.Context(), writer, f.slug, keepPath, dropPath)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Relinked)
	assert.Contains(t, mustGet(t, svc, writer, f.slug, keepPath).Content, "# Checks", "the kept document took the dropped one's block")

	for _, p := range changed {
		v := mustGet(t, svc, writer, f.slug, p)
		assert.Equal(t, okf.TrustUnverified, v.TrustTier, p)
		c, err := okf.ParseConcept(p, "", []byte(v.Content))
		require.NoError(t, err)
		require.NotNil(t, c.Generated)
		require.True(t, c.Generated.HasAt, p)
		assert.True(t, c.Generated.At.After(verifiedAt), "%s: the stamp stands one second past the verification's second", p)
		require.Len(t, c.Verified, 1, p)
		assert.Equal(t, "human:bob", c.Verified[0].By, p)
		assert.True(t, c.Verified[0].At.Equal(verifiedAt), "%s: the verification stands as it was written", p)
		assert.Equal(t, okf.TrustUnverified, c.TrustTier(), p)
	}
}
