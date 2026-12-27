package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

func newService(t *testing.T, provider embed.Provider) (*Service, store.Store) {
	t.Helper()
	repo := teststore.Store(t)
	svc := New(repo, provider, slog.New(slog.DiscardHandler), Config{})
	return svc, repo
}

// writeFiles lays out a bundle directory: path → content.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	return root
}

const chatFile = `---
type: Service
title: chat
description: Telegram bridge + MCP
tags: [backend]
generated: { by: human:svetlovtech, at: 2026-11-09T13:47:00Z }
verified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }
---
# chat

Прямой SSH запрещён, всё деплоится ansible'ом. См. [joy](/services/joy.md).
`

const joyFile = `---
type: Service
title: joy
---
# joy

Аренда квартир. Порт 8110.
`

var tokenSeq int

// releaseOnce frees a held goroutine exactly once — by the test when it
// gets there, by the cleanup when an assertion stops it first, so a failed
// test never leaves the other one waiting.
func releaseOnce(t *testing.T, ch chan struct{}) func() {
	t.Helper()
	var once sync.Once
	free := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(free)
	return free
}

func token(t *testing.T, svc *Service, scopes ...string) *store.Token {
	t.Helper()
	tokenSeq++
	_, tok, err := svc.tokens.CreateToken(t.Context(), "agent", "agent-"+strconv.Itoa(tokenSeq), scopes, nil)
	require.NoError(t, err)
	return tok
}

// withoutLint is an import's stats with the lint apart: a comparison of a
// whole ImportStats is about the store's counts, and what the linter found
// in the fixture is asserted by the lint's own tests — the top rules here.
func withoutLint(st *ImportStats) ImportStats {
	out := *st
	out.Lint = ImportLint{}
	return out
}

func TestImportExportRoundTrip(t *testing.T) {
	svc, _ := newService(t, nil)
	root := writeFiles(t, map[string]string{
		fileNameIndex:      "---\nokf_version: \"0.3\"\ntitle: Ops\n---\n# Ops\n",
		fileNameLog:        "# Log\n",
		"README.md":        "not a concept\n",
		"services/chat.md": chatFile,
		"services/joy.md":  joyFile,
		"images/diag.png":  "png",
	})

	st, err := svc.ImportBundle(t.Context(), "import", root, fixtureOps, false, false)
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 2, Created: 2, Pending: 2, Edges: 1, Complete: true}, withoutLint(st),
		"two concepts with one chunk each, one edge chat -> joy")
	// What the linter found is the directory's: mostly the two one-word titles, and a tie goes in id order.
	assert.Equal(t, []RuleCount{{ID: "CAPSA-I016", Severity: okf.SeverityInfo, Count: 2}, {ID: "OKF-I002", Severity: okf.SeverityInfo, Count: 1},
		{ID: "OKF-I003", Severity: okf.SeverityInfo, Count: 1}, {ID: "OKF-I014", Severity: okf.SeverityInfo, Count: 1}}, st.Lint.TopRules)

	b, err := svc.bundle(t.Context(), fixtureOps)
	require.NoError(t, err)
	assert.Equal(t, "Ops", b.Title)
	assert.Equal(t, "0.3", b.OKFVersion)
	var settings map[string]any
	require.NoError(t, json.Unmarshal(b.Settings, &settings))
	assert.Equal(t, "none", settings["embedding"].(map[string]any)["provider"], "no provider: recorded in the bundle settings")

	c, err := svc.GetConcept(t.Context(), token(t, svc, store.ScopeRead), fixtureOps, "services/chat")
	require.NoError(t, err)
	assert.Equal(t, chatFile, c.Content, "stored verbatim")
	assert.Equal(t, "human-reviewed", c.TrustTier)
	assert.False(t, c.Stale)
	assert.Equal(t, []string{"backend"}, c.Tags)
	require.Len(t, c.Neighbors, 1)
	assert.Equal(t, "services/joy", c.Neighbors[0].Path)

	// Re-import: nothing changes.
	st, err = svc.ImportBundle(t.Context(), "import", root, fixtureOps, true, false)
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 2, Unchanged: 2, Edges: 1, Pending: 2, Complete: true, Prune: &PruneOutcome{Of: 2}}, withoutLint(st),
		"nothing changes, nothing to prune; the chunks still wait for a provider")

	// A changed file becomes version 2; a removed file is pruned only on request.
	require.NoError(t, os.WriteFile(filepath.Join(root, "services", "joy.md"), []byte(strings.Replace(joyFile, "8110", "8111", 1)), 0o600))
	require.NoError(t, os.Remove(filepath.Join(root, "services", "chat.md")))
	st, err = svc.ImportBundle(t.Context(), "import", root, fixtureOps, false, false)
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 1, Updated: 1, Edges: 1, Pending: 2, Complete: true}, withoutLint(st),
		"the new chunk waits, and so does chat's (no provider); the relink is the stored bundle's, so chat's link to joy stays until the prune takes chat")
	_, err = svc.GetConcept(t.Context(), token(t, svc, store.ScopeRead), fixtureOps, "services/chat")
	require.NoError(t, err, "still there without prune")
	st, err = svc.ImportBundle(t.Context(), "import", root, fixtureOps, true, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Removed)
	_, err = svc.GetConcept(t.Context(), token(t, svc, store.ScopeRead), fixtureOps, "services/chat")
	require.ErrorIs(t, err, store.ErrNotFound)
	c, err = svc.GetConcept(t.Context(), token(t, svc, store.ScopeRead), fixtureOps, "services/joy")
	require.NoError(t, err)
	assert.Equal(t, 2, c.Version)

	// Export reproduces the files byte for byte and regenerates index.md.
	out := t.TempDir()
	n, err := svc.ExportBundle(t.Context(), fixtureOps, out, false)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	raw, err := os.ReadFile(filepath.Join(out, "services", "joy.md"))
	require.NoError(t, err)
	assert.Equal(t, strings.Replace(joyFile, "8110", "8111", 1), string(raw))
	idx, err := os.ReadFile(filepath.Join(out, fileNameIndex))
	require.NoError(t, err)
	assert.Contains(t, string(idx), "okf_version")
	assert.Contains(t, string(idx), "(services/joy.md)")

	_, err = svc.ExportBundle(t.Context(), "nope", out, false)
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.ImportBundle(t.Context(), "import", filepath.Join(root, "missing"), fixtureOps, false, false)
	require.Error(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", root, "Bad Slug", false, false)
	require.ErrorIs(t, err, ErrInvalidPath)

	// wrap: the README without a type becomes a concept with synthesized
	// frontmatter; a re-import of the same file is not a new version (the
	// change detection is by the original file, not by the timestamp).
	require.NoError(t, os.WriteFile(filepath.Join(root, "services", "joy.md"), []byte(joyFile), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "README.md"), []byte("# Ops readme\n\nHow to run things.\n"), 0o600))
	st, err = svc.ImportBundle(t.Context(), "import", root, "wrapped", false, true)
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 2, Created: 2, Pending: 2, Complete: true}, withoutLint(st), "joy.md (a concept) and the wrapped README")
	c, err = svc.GetConcept(t.Context(), token(t, svc, store.ScopeRead), "wrapped", "README")
	require.NoError(t, err)
	assert.Equal(t, "Ops readme", c.Title)
	assert.Equal(t, "Document", c.Type)
	assert.Contains(t, c.Content, "How to run things.")
	assert.Equal(t, 1, c.Version)
	st, err = svc.ImportBundle(t.Context(), "import", root, "wrapped", false, true)
	require.NoError(t, err)
	assert.Equal(t, 2, st.Unchanged, "unchanged")
	c, err = svc.GetConcept(t.Context(), token(t, svc, store.ScopeRead), "wrapped", "README")
	require.NoError(t, err)
	assert.Equal(t, 1, c.Version)
}

// `capsa import` writes with no token, so it holds no lease: a task a live lease
// sits on is left alone — not written, no version, no row, not pruned (docs/tasks.md
// §3). A claim rewrites the status, so the directory the task came from differs
// from it already: the file is left as its holder has it. A lease that ran out is free.
func TestImportLeavesAClaimedTaskAlone(t *testing.T) {
	repo, db, _ := teststore.StoreOnDB(t)
	var logs bytes.Buffer
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	f := serviceFixture{svc: svc, repo: repo, db: db, slug: "kb"}
	holder := token(t, svc, store.ScopeWrite)
	const (
		factFile = "---\ntype: Note\ntitle: Fact\ndescription: A fact.\n---\n# Fact\n\nA fact that [held](../tasks/held.md) relies on.\n"
		goneFile = "---\ntype: Note\ntitle: Gone\n---\n# Gone\n\nRemoved from the directory later.\n"
		sameFile = "---\ntype: Task\ntitle: Same\nstatus: in_progress\n---\n# Same\n\nStored in progress, as the directory has it.\n"
		heldFile = "---\ntype: Task\ntitle: Held\nstatus: open\n---\n# Held\n\nDo it, and see [fact](../notes/fact.md).\n"
		freeFile = "---\ntype: Task\ntitle: Free\nstatus: open\n---\n# Free\n\nReady to take.\n"
	)
	root := writeFiles(t, map[string]string{
		"notes/fact.md": factFile, "notes/gone.md": goneFile,
		"tasks/same.md": sameFile, "tasks/held.md": heldFile, "tasks/free.md": freeFile,
	})
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, 5, st.Created)
	assert.Equal(t, 2, st.Edges, "held → fact and fact → held")
	assert.Zero(t, st.ClaimedLeft)

	// A worker holds two tasks; a third's lease ran out. The claim of
	// `same` writes nothing — it is in progress already.
	_, err = svc.ClaimTask(t.Context(), holder, "kb", "tasks/held", "worker-a")
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), holder, "kb", "tasks/same", "worker-a")
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), holder, "kb", "tasks/free", "worker-b")
	require.NoError(t, err)
	f.expire(t, "tasks/free")
	assert.Equal(t, 2, f.get(t, "tasks/held").Version, "created, claimed")
	bundle, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	held, err := repo.GetConcept(t.Context(), bundle.ID, "tasks/held")
	require.NoError(t, err)
	since, err := svc.Changes(t.Context(), holder, new(int64(0)), "", 0)
	require.NoError(t, err)

	// The directory goes on without the holder; the import leaves the task as its holder has it.
	changed := strings.Replace(heldFile, "status: open\n", "status: open\nx-capsa-depends-on: [tasks/free]\n", 1)
	changed = strings.Replace(changed, "Do it, and see [fact](../notes/fact.md).", "Changed by the operator: do it differently.", 1)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tasks", "held.md"), []byte(changed), 0o600))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err, "the import did what it could: it succeeds")
	assert.Equal(t, ImportStats{Concepts: 5, Unchanged: 3, Kept: 1, Conflicts: 1, Edges: 2, Pending: st.Pending, Lint: st.Lint, Complete: true}, *st,
		"fact, gone and same unchanged, free kept, held a conflict; the store is the stored file's")
	got := f.get(t, "tasks/held")
	assert.Equal(t, held.Version, got.Version, "no version over the claimed task")
	assert.Equal(t, held.Content, got.Content, "and not a byte of the directory's file")
	lease, has := f.lease(t, "tasks/held")
	require.True(t, has)
	assert.True(t, lease.Live, "the holder's lease is intact")
	assert.Equal(t, "worker-a", lease.Holder)
	free := f.get(t, "tasks/free")
	assert.Equal(t, 2, free.Version, "its claim moved it and the file did not change: what capsa holds stands")
	assert.Equal(t, okf.TaskInProgress, free.Status)
	same := f.get(t, "tasks/same")
	assert.Equal(t, 1, same.Version, "a file that does not change the claimed task is the no-op it always was")
	_, has = f.lease(t, "tasks/same")
	assert.True(t, has, "and its lease too")

	// The store is the stored file's, not the directory's.
	deps, err := repo.ListDependsOn(t.Context(), []int64{held.ID})
	require.NoError(t, err)
	assert.Empty(t, deps, "x-capsa-depends-on from the directory's file is not stored")
	nb, err := repo.ListNeighbors(t.Context(), held.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []store.Neighbor{{Path: "notes/fact", Type: "Note", Title: "Fact", Kind: okf.EdgeLink, Out: true}, {Path: "notes/fact", Type: "Note", Title: "Fact", Kind: okf.EdgeLink, Out: false}}, nb,
		"the stored file's links, both ways")

	// The rows: the import stored nothing, so it is no change and writes no row of its own, as the
	// task writes none; the log still says what was left alone.
	rows := 0
	for _, a := range auditEntries(t, repo) {
		if a.Action == auditBundleImport && a.Path == root {
			rows++
		}
	}
	assert.Equal(t, 1, rows, "the first import's row alone: the second changed nothing")
	page, err := svc.Changes(t.Context(), holder, new(since.Next), "", 0)
	require.NoError(t, err)
	assert.Empty(t, kinds(page), "a kept or a conflicting task is no change: no row, in the feed or the log, and neither is the import")
	assert.Contains(t, logs.String(), "import left files alone")
	assert.Contains(t, logs.String(), "count=1")
	assert.Contains(t, logs.String(), "paths=[tasks/held]")
	assert.NotContains(t, logs.String(), "Changed by the operator", "identifiers only: not a byte of the file")

	// --prune with the directory losing the claimed task, and a note: the
	// note goes, the task stays — with its row, its lease and its edges.
	require.NoError(t, os.Remove(filepath.Join(root, "tasks", "held.md")))
	require.NoError(t, os.Remove(filepath.Join(root, "notes", "gone.md")))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", true, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Removed, "the note")
	assert.Equal(t, &PruneOutcome{Of: 3, Deleted: 1, KeptNative: 1}, st.Prune, "the held task is not the import's to take back")
	assert.Zero(t, st.ClaimedLeft, "its claim wrote it: the prune never asks its lease")
	assert.Equal(t, 2, st.Edges, "its edges stay, as its row does")
	_, err = svc.GetConcept(t.Context(), holder, "kb", "notes/gone")
	require.ErrorIs(t, err, store.ErrNotFound)
	got = f.get(t, "tasks/held")
	assert.Equal(t, held.Version, got.Version)
	assert.Equal(t, held.Content, got.Content)
	nb, err = repo.ListNeighbors(t.Context(), held.ID)
	require.NoError(t, err)
	assert.Len(t, nb, 2, "fact ↔ held still")
	audit := mustAudit(t, repo, auditBundleImport, root)
	pruned, ok := mustKey(t, audit.Detail, "prune").(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 1, pruned["kept_native"])
	assert.NotNil(t, auditOf(auditEntries(t, repo), "concept.delete", "notes/gone"))
	assert.Nil(t, auditOf(auditEntries(t, repo), "concept.delete", "tasks/held"), "no delete row for a task that was not deleted")
	assert.Contains(t, logs.String(), "paths=[tasks/held]")

	// Once the task is free, its release wrote what the file says of the status: the file alone
	// changed since the last import, and it lands — the body and the dependency.
	_, err = svc.ReleaseTask(t.Context(), holder, "kb", "tasks/held")
	require.NoError(t, err)
	released := f.get(t, "tasks/held")
	require.NoError(t, os.WriteFile(filepath.Join(root, "tasks", "held.md"), []byte(changed), 0o600))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", true, false)
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 4, Unchanged: 2, Kept: 1, Updated: 1, Edges: 2, Pending: st.Pending, Lint: st.Lint, Complete: true,
		Prune: &PruneOutcome{Of: 2}}, *st, "nothing to prune")
	got = f.get(t, "tasks/held")
	assert.Equal(t, released.Version+1, got.Version)
	assert.Contains(t, got.Content, "Changed by the operator: do it differently.")
	deps, err = repo.ListDependsOn(t.Context(), []int64{held.ID})
	require.NoError(t, err)
	assert.Equal(t, []store.DependencyEdge{{SrcPath: "tasks/held", DstPath: "tasks/free", DstStatus: okf.TaskInProgress}}, deps,
		"free is as its claim left it: the janitor opens it, not the import")
	assert.NotContains(t, logs.String(), "left claimed tasks")
}

// A task imported open, claimed — the claim rewrites the status — and the same
// directory imported again, unchanged: it is left alone.
func TestImportLeavesATaskTheDirectoryStillCallsOpen(t *testing.T) {
	f := newServiceFixture(t)
	holder := token(t, f.svc, store.ScopeWrite)
	root := writeFiles(t, map[string]string{
		"notes/fact.md": "---\ntype: Note\ntitle: Fact\n---\n# Fact\n\nA fact.\n",
		"tasks/held.md": "---\ntype: Task\ntitle: Held\nstatus: open\n---\n# Held\n\nDo it.\n",
	})
	_, err := f.svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), holder, "kb", "tasks/held", "worker-a")
	require.NoError(t, err)
	require.Equal(t, 2, f.get(t, "tasks/held").Version, "created, claimed")

	st, err := f.svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 2, Unchanged: 1, Kept: 1, Edges: st.Edges, Pending: st.Pending, Lint: st.Lint, Complete: true}, *st,
		"the note unchanged; the task, whose stored status the claim moved, kept")
	got := f.get(t, "tasks/held")
	assert.Equal(t, 2, got.Version, "not written back to open under the holder")
	assert.Equal(t, okf.TaskInProgress, got.Status)
	lease, has := f.lease(t, "tasks/held")
	require.True(t, has)
	assert.True(t, lease.Live)
	assert.Equal(t, "worker-a", lease.Holder)
}

func TestPutAndIndex(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, repo := newService(t, fake)
	tok := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), tok, "kb", "howto/vectors", "---\ntitle: no type\n---\nbody")
	require.ErrorIs(t, err, ErrInvalidConcept)
	for _, bad := range []string{"", "/abs", fixtureDotDotX, "a/../../b", "index", "sub/log"} {
		_, _, err := svc.PutConcept(t.Context(), tok, "kb", bad, "---\ntype: x\n---\n")
		require.ErrorIs(t, err, ErrInvalidPath, bad)
	}

	v, created, err := svc.PutConcept(t.Context(), tok, "kb", "howto/runet-ip.md", `---
type: How-to
title: runet-ip
---
# runet-ip

Контейнер backend_runet_ip слушает порт 8115 в проде.
`)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, 1, v.Version)
	assert.Equal(t, "kb", v.Bundle)
	assert.Equal(t, "howto/runet-ip", v.Path)
	b, _ := svc.bundle(t.Context(), "kb")
	pending, err := repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Equal(t, 0, pending, "the concept is embedded at once when the provider answers")
	var settings map[string]any
	require.NoError(t, json.Unmarshal(b.Settings, &settings))
	assert.Equal(t, "fake", settings["embedding"].(map[string]any)["model"])

	// Same content: no new version. Changed: version 2.
	_, created, err = svc.PutConcept(t.Context(), tok, "kb", "howto/runet-ip", v.Content)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 1, v.Version)
	v, created, err = svc.PutConcept(t.Context(), tok, "kb", "howto/runet-ip", strings.Replace(v.Content, "8115", "8116", 1))
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, v.Version)

	// Vector search through the fake embedder finds the concept by its words.
	res, err := svc.Search(t.Context(), tok, &Query{Text: "какой порт у контейнера runet-ip", Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, ModeVector, res.Mode)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "howto/runet-ip", res.Hits[0].Path)
	assert.Contains(t, res.Hits[0].Text, "8116")
	assert.False(t, res.LowConfidence, "one clear candidate with a lexical embedder")

	// Every search is logged.
	queries, err := repo.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.Equal(t, ModeVector, queries[0].Mode)
	assert.Equal(t, int64(1), int64(queries[0].Results))

	// Deprecate: status and superseded_by land in the frontmatter of a new version.
	v, err = svc.DeprecateConcept(t.Context(), tok, "kb", "howto/runet-ip", "howto/memory")
	require.NoError(t, err)
	assert.Equal(t, okf.StatusDeprecated, v.Status)
	assert.Equal(t, "/howto/memory.md", v.SupersededBy)
	assert.Equal(t, 3, v.Version)
	assert.Contains(t, v.Content, "status: deprecated\n")
	assert.Contains(t, v.Content, "superseded_by: /howto/memory.md\n")
	assert.True(t, okf.IsConceptFile("howto/runet-ip.md"))
	res, err = svc.Search(t.Context(), tok, &Query{Text: "порт контейнера", Bundle: "kb"})
	require.NoError(t, err)
	assert.Empty(t, res.Hits, "deprecated concepts are not current knowledge")
	assert.True(t, res.LowConfidence)
	res, err = svc.Search(t.Context(), tok, &Query{Text: "порт контейнера", Bundle: "kb", IncludeNotCurrent: true})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 1)

	// Audit trail.
	audit, err := repo.RecentAudit(t.Context(), 20)
	require.NoError(t, err)
	actions := make([]string, 0, len(audit))
	for _, a := range audit {
		actions = append(actions, a.Action)
	}
	assert.Contains(t, actions, auditConceptPut)
	assert.Contains(t, actions, "token.create")
}

func TestSetFrontmatterKeys(t *testing.T) {
	got, err := setFrontmatterKeys("---\ntype: x\ntitle: t\nstatus: stable\n---\nbody\n", map[string]string{fixtureStatus: okf.StatusDeprecated, fixtureSupersededBy: fixturePathNewMd})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: x\nsuperseded_by: /new.md\ntitle: t\nstatus: deprecated\n---\nbody\n", got, "new keys go right after type")
	got, err = setFrontmatterKeys("---\ntype: x\nsuperseded_by: /old.md\n---\nbody", map[string]string{fixtureSupersededBy: ""})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: x\n---\nbody", got, "an empty value removes the key")
	_, err = setFrontmatterKeys("no frontmatter", nil)
	require.ErrorIs(t, err, ErrInvalidConcept)
	_, err = setFrontmatterKeys("---\ntype: x\n", nil)
	require.ErrorIs(t, err, ErrInvalidConcept, "a block that never closes")

	// A CRLF file keeps every line break, a byte order mark stays in front,
	// and a new line takes the file's own break.
	got, err = setFrontmatterKeys("\ufeff---\r\ntype: x\r\nstatus: stable\r\n---\r\n\r\nbody\r\n", map[string]string{fixtureStatus: okf.StatusDeprecated, fixtureSupersededBy: fixturePathNewMd})
	require.NoError(t, err)
	assert.Equal(t, "\ufeff---\r\ntype: x\r\nsuperseded_by: /new.md\r\nstatus: deprecated\r\n---\r\n\r\nbody\r\n", got)
	got, err = setFrontmatterKeys("---\r\ntype: x\r\nsuperseded_by: /old.md\r\n---\r\nbody\r\n", map[string]string{fixtureSupersededBy: ""})
	require.NoError(t, err)
	assert.Equal(t, "---\r\ntype: x\r\n---\r\nbody\r\n", got, "a removed line takes its line break with it")

	// What is not changed stays byte for byte: the blank line after the block, and the body's own indentation.
	got, err = setFrontmatterKeys("---\ntype: x\n---\n\n  indented body\n", map[string]string{fixtureStatus: okf.StatusDeprecated})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: x\nstatus: deprecated\n---\n\n  indented body\n", got)
	got, err = setFrontmatterKeys("---\r\n---\r\n\r\nbody\r\n", map[string]string{"type": "Note"})
	require.NoError(t, err)
	assert.Equal(t, "---\r\ntype: Note\r\n---\r\n\r\nbody\r\n", got, "an empty block takes the key with the file's line break")
	got, err = setFrontmatterKeys("---\ntype: x\n---", map[string]string{fixtureStatus: okf.StatusDeprecated})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: x\nstatus: deprecated\n---", got, "a file that ends with the delimiter")
	// Several new keys land in a fixed order whatever the map's iteration.
	got, err = setFrontmatterKeys("---\ntype: x\n---\n", map[string]string{fixtureStatus: okf.StatusDeprecated, fixtureSupersededBy: fixturePathNewMd})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: x\nstatus: deprecated\nsuperseded_by: /new.md\n---\n", got)
}

func TestSearchFallbackAndScope(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeWrite)
	tok := token(t, svc, store.ScopeRead)
	// The service checks the write scope itself, whatever the transport did.
	const host = "---\ntype: Host\n---\nПорт 8115 занят сервисом runet-ip, контейнер backend_runet_ip.\n"
	_, _, err := svc.PutConcept(t.Context(), tok, "kb", "hosts/contabo-main", host)
	require.ErrorIs(t, err, ErrForbidden, "a read token does not write")
	assert.Contains(t, err.Error(), `"write" scope`)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "hosts/contabo-main", host)
	require.NoError(t, err)

	fake.Err = errors.New("provider down")
	res, err := svc.Search(t.Context(), tok, &Query{Text: "какой сервис на порту 8115", Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, ftsMode, res.Mode)
	assert.Contains(t, res.Fallback, "embedding provider failed")
	assert.Contains(t, res.Fallback, "provider down")
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "hosts/contabo-main", res.Hits[0].Path)
	assert.False(t, res.LowConfidence, "confidence is a vector-mode signal")

	fake.Err = nil
	_, err = svc.Search(t.Context(), tok, &Query{Text: "проверка доступа к бандлу", Bundle: "nope"})
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Search(t.Context(), tok, &Query{Text: "   "})
	require.ErrorIs(t, err, ErrInvalidQuery)

	// No provider at all: full-text from the start.
	plain, _ := newService(t, nil)
	ptok := token(t, plain, store.ScopeWrite)
	_, _, err = plain.PutConcept(t.Context(), ptok, "kb", "a", "---\ntype: x\n---\nЛокальная проверка\n")
	require.NoError(t, err, "a put without a provider still stores the concept")
	res, err = plain.Search(t.Context(), ptok, &Query{Text: "локальная проверка", Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, ftsMode, res.Mode)
	assert.Equal(t, "no embedding provider configured", res.Fallback)
	_, err = plain.IndexPending(t.Context(), 10)
	assert.ErrorIs(t, err, ErrNoEmbeddings)
}

func TestTokenScopesAndBundles(t *testing.T) {
	svc, _ := newService(t, nil)
	_, err := svc.CreateBundle(t.Context(), "admin", fixtureOps, "Operations", "runbooks")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "Bad Slug", "", "")
	require.ErrorIs(t, err, ErrInvalidPath)
	_, err = svc.CreateBundle(t.Context(), "admin", fixtureOps, "", "")
	require.ErrorIs(t, err, ErrExists, "a slug is unique")

	// Bundle restriction: the token may touch ops, not another bundle.
	plaintext, tok, err := svc.tokens.CreateToken(t.Context(), "admin", "reader", []string{store.ScopeRead, store.ScopeWrite}, []string{fixtureOps})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(plaintext, "sk-capsa-"))
	assert.Len(t, plaintext, 41)
	assert.Equal(t, plaintext[:16], tok.Prefix)
	assert.NotContains(t, tok.TokenHash, plaintext, "only the hash is stored")

	got, err := svc.tokens.Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	assert.Equal(t, tok.ID, got.ID)
	_, err = svc.tokens.Authenticate(t.Context(), plaintext+"x")
	require.ErrorIs(t, err, store.ErrNotFound)

	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "r", []string{"root"}, nil)
	require.ErrorIs(t, err, ErrInvalidScope)
	// The scope that left with Skills is refused by name, as removed.
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "r", []string{"write", "skills"}, nil)
	require.ErrorIs(t, err, ErrInvalidScope)
	require.ErrorContains(t, err, `unknown scope: "skills"`)
	require.ErrorContains(t, err, "removed")
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "r", nil, []string{"ghost"})
	require.ErrorIs(t, err, ErrNoBundle)
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", " ", nil, nil)
	require.Error(t, err)
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "default", nil, nil)
	require.NoError(t, err, "no scopes means read, no bundles means all")

	// Bundle restriction: the token may touch ops, not another bundle.
	_, _, err = svc.PutConcept(t.Context(), tok, fixtureOps, "a", "---\ntype: x\n---\n")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "kb", "", "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, "kb", "a", "---\ntype: x\n---\n")
	require.ErrorIs(t, err, ErrNoBundle, "another bundle answers as an unknown one")
	require.NoError(t, svc.tokens.RevokeToken(t.Context(), "admin", tok.ID))
	_, err = svc.tokens.Authenticate(t.Context(), plaintext)
	require.ErrorIs(t, err, ErrForbidden)
	list, err := svc.tokens.ListTokens(t.Context())
	require.NoError(t, err)
	assert.Len(t, list, 2)
	require.ErrorIs(t, svc.tokens.RevokeToken(t.Context(), "admin", "00000000-0000-0000-0000-000000000000"), store.ErrNotFound)

	st, err := svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Len(t, st.Bundles, 2)
	assert.Equal(t, 2, st.Tokens)
}

// The audit row of a mint names the token by its prefix — the 16 characters a listing shows — and
// carries never the value: the secret exists on the minting command's answer alone.
func TestATokenMintNamesItsPrefixInTheAudit(t *testing.T) {
	svc, _ := newService(t, nil)
	plaintext, _, err := svc.tokens.CreateToken(t.Context(), "admin", "audit", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	entries, err := svc.repo.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "token.create", entries[0].Action)
	assert.Equal(t, "admin", entries[0].Actor)
	assert.Equal(t, "audit", entries[0].Path)
	var detail map[string]any
	require.NoError(t, json.Unmarshal(entries[0].Detail, &detail))
	assert.Equal(t, plaintext[:16], detail["prefix"], "the row names the mint by its 16-character prefix")
	assert.NotContains(t, string(entries[0].Detail), plaintext, "never the whole value")
	assert.NotContains(t, string(entries[0].Detail), hashToken(plaintext), "never the hash")
}

func TestIndexPendingAndStats(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	fake.Err = errors.New("down at import time")
	svc, repo := newService(t, fake)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: x\n---\n" + strings.Repeat("alpha beta gamma delta epsilon zeta eta theta\n\n", 60),
		fileNameB: "---\ntype: y\n---\ndelta\n",
	})
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, 4, st.Pending, "a long body is chunked; the provider was down so everything waits")

	fake.Err = nil
	n, err := svc.IndexPending(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, 1, n.Embedded)
	n, err = svc.IndexPending(t.Context(), 100)
	require.NoError(t, err)
	assert.Equal(t, 3, n.Embedded)
	n, err = svc.IndexPending(t.Context(), 100)
	require.NoError(t, err)
	assert.Equal(t, 0, n.Embedded)

	b, _ := svc.bundle(t.Context(), "kb")
	pending, err := repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Equal(t, 0, pending)
	var settings map[string]any
	require.NoError(t, json.Unmarshal(b.Settings, &settings))
	assert.Equal(t, "fake", settings["embedding"].(map[string]any)["model"])

	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, 0, st.Pending, "a re-import leaves the embeddings alone")
}

func TestTerms(t *testing.T) {
	assert.Equal(t, []string{"какой", "порт", "runet", "ip"}, terms("  Какой ПОРТ у runet-ip? "), "one-letter words are dropped")
	assert.Empty(t, terms("a -"))
	var many strings.Builder
	for i := range 40 {
		fmt.Fprintf(&many, "word%d ", i)
	}
	assert.Len(t, terms(many.String()), 32, "capped")
}

func TestSearchAcrossBundlesAndFilters(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFake(store.VectorDim))
	tok := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for _, slug := range []string{"kb", fixtureOps} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, fixtureDeploy, "---\ntype: Playbook\ntags: [prod]\n---\nДеплой через ansible playbook\n")
		require.NoError(t, err)
	}
	_, _, err := svc.PutConcept(t.Context(), tok, "kb", "hosts", "---\ntype: Host\ntags: [dev]\n---\nХост dev-lab для деплоя\n")
	require.NoError(t, err)

	res, err := svc.Search(t.Context(), tok, &Query{Text: fixtureDeployAnsibleRu})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 3, "every bundle the token may read (the host chunk shares the stem депло-)")
	res, err = svc.Search(t.Context(), tok, &Query{Text: fixtureDeployRu, Type: "Host"})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "hosts", res.Hits[0].Path)
	res, err = svc.Search(t.Context(), tok, &Query{Text: fixtureDeployRu, Tags: []string{"prod"}})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 2)
	res, err = svc.Search(t.Context(), tok, &Query{Text: fixtureDeployRu, Bundle: fixtureOps})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, fixtureOps, res.Hits[0].Bundle)
	assert.Greater(t, res.Hits[0].Score, float32(0))

	// Key boost: a chunk with the literal term beats an equal neighbour.
	hits := lexRerank([]store.Hit{
		{ConceptID: 1, Text: "про это", Score: 0.5},
		{ConceptID: 2, Text: "про runet-ip", Score: 0.5},
	}, []string{"runet-ip"}, 5)
	require.Len(t, hits, 2)
	assert.Equal(t, int64(2), hits[0].ConceptID)
	assert.InDelta(t, 0.52, hits[0].Score, 1e-6)
	assert.InDelta(t, 0.5, hits[1].Score, 1e-6)

	// Diversity: one chunk of one concept among the first eight.
	many := make([]store.Hit, 0, 8)
	for i := range 5 {
		many = append(many, store.Hit{ConceptID: 1, Score: float32(5 - i)})
	}
	for i := range 3 {
		many = append(many, store.Hit{ConceptID: 2, Score: float32(3 - i)})
	}
	hits = lexRerank(many, nil, 5)
	require.Len(t, hits, 2, "one of concept 1, one of concept 2; the rest of both are held back in the window")
	assert.Equal(t, []int64{1, 2}, []int64{hits[0].ConceptID, hits[1].ConceptID})

	assert.True(t, lowConfidence(nil))
	assert.True(t, lowConfidence([]float32{0.2}))
	assert.True(t, lowConfidence([]float32{0.6, 0.595}))
	assert.False(t, lowConfidence([]float32{0.6, 0.5}))
}

// Grep is narrowed to a path prefix and to what is not stale, as Search is:
// the line of a stale concept never shows under exclude and a fresh one's
// never under only. A prefix nothing is under is an empty page, not an
// error; a page under a stale filter continues behind its last line kept.
func TestGrepIsNarrowedToAPathPrefixAndToStale(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for path, frontmatter := range map[string]string{
		"facts/one":    "---\ntype: Note\n---\n",
		"facts/old":    "---\ntype: Note\nstale_after: 2020-01-01\n---\n",
		"glossary/two": "---\ntype: Note\n---\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, fixtureAlpha, path, frontmatter+"реестр порта\n")
		require.NoError(t, err)
	}
	paths := func(page *GrepPage) []string {
		if len(page.Matches) == 0 {
			return nil
		}
		out := make([]string, 0, len(page.Matches))
		for _, m := range page.Matches {
			out = append(out, m.Path)
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		q        GrepQuery
		want     []string
		filtered int
	}{
		{"every path", GrepQuery{Needle: "реестр"}, []string{"facts/old", "facts/one", "glossary/two"}, 0},
		{"a path prefix", GrepQuery{Needle: "реестр", PathPrefix: "facts/"}, []string{"facts/old", "facts/one"}, 0},
		{"a prefix nothing is under", GrepQuery{Needle: "реестр", PathPrefix: "nowhere/"}, nil, 0},
		{"not stale", GrepQuery{Needle: "реестр", Stale: store.StaleExclude}, []string{"facts/one", "glossary/two"}, 1},
		{"stale only", GrepQuery{Needle: "реестр", Stale: store.StaleOnly}, []string{"facts/old"}, 2},
		{"a prefix and not stale", GrepQuery{Needle: "реестр", PathPrefix: "facts/", Stale: store.StaleExclude}, []string{"facts/one"}, 1},
	} {
		page, err := svc.Grep(t.Context(), writer, fixtureAlpha, &tc.q)
		require.NoError(t, err, tc.name)
		assert.Equal(t, tc.want, paths(page), tc.name)
		assert.Equal(t, tc.filtered, page.Filtered, tc.name)
		assert.Nil(t, page.Next, tc.name)
	}

	// Two pages under the stale filter: the second starts behind the last line kept.
	first, err := svc.Grep(t.Context(), writer, fixtureAlpha, &GrepQuery{Needle: "реестр", Stale: store.StaleExclude, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"facts/one"}, paths(first))
	assert.Equal(t, 1, first.Filtered)
	require.NotNil(t, first.Next)
	rest, err := svc.Grep(t.Context(), writer, fixtureAlpha, &GrepQuery{Needle: "реестр", Stale: store.StaleExclude, Limit: 1, After: first.Next})
	require.NoError(t, err)
	assert.Equal(t, []string{"glossary/two"}, paths(rest))
	assert.Nil(t, rest.Next)

	_, err = svc.Grep(t.Context(), writer, fixtureAlpha, &GrepQuery{Needle: "реестр", Stale: "sometimes"})
	require.ErrorIs(t, err, ErrInvalidStale)
}

// A token restricted to one bundle finds nothing from the other — in the vector
// mode, in the full-text fallback, and when the request names no bundle at all: the
// restriction must not live only in the branch that resolves a bundle name. A base in
// a database of its own is the root package's case, through the server's wiring:
// TestWithTheSettingOnTheRestrictionHoldsInEveryDatabaseAsked (base_own_test.go).
func TestTokenBundleRestrictionHoldsInEverySearchMode(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeWrite)
	var err error
	for slug, text := range map[string]string{
		fixtureAlpha: "Альфа-деплой идёт через ansible на contabo-main",
		fixtureBeta:  "Бета-деплой идёт через docker compose на rpi8gb",
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, fixtureDeploy, "---\ntype: Playbook\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	_, err = svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)
	// The same restriction on a write: the token reads and writes alpha only.
	_, reader, err := svc.tokens.CreateToken(t.Context(), "admin", "alpha-only", []string{store.ScopeRead, store.ScopeWrite}, []string{fixtureAlpha})
	require.NoError(t, err)

	only := func(res *Result) []string {
		bundles := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			bundles = append(bundles, h.Bundle)
		}
		return bundles
	}
	// The hybrid is the default, so its case is first: the fusion reads both legs, and the
	// restriction is the start of each. The word case asks the leg by name; the fallback case
	// is the hybrid's when the provider fails.
	for _, tc := range []struct {
		name string
		mode string
		down bool
	}{
		{ModeHybrid, "", false},
		{modeFTS, "", true},
		{ModeVector, ModeVector, false},
		{modeFTS, ModeWord, false},
	} {
		name := tc.name
		fake.Err = nil
		if tc.down {
			fake.Err = errors.New("provider down")
		}
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Mode: tc.mode})
		require.NoError(t, err, name)
		require.NotEmpty(t, res.Hits, name)
		assert.Equal(t, name, res.Mode, "the mode the case is named after")
		assert.NotContains(t, only(res), fixtureBeta, "%s: no bundle named, still only the token's bundle", name)

		_, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Bundle: fixtureBeta})
		require.ErrorIs(t, err, ErrNoBundle, "%s: a foreign bundle reads as not found, like an unknown one", name)

		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Bundle: fixtureAlpha})
		require.NoError(t, err, name)
		require.Len(t, res.Hits, 1, name)

		// A created range is a filter beside the restriction: inside a range that keeps every concept the
		// token's bundle alone answers, and a range nothing was written in answers nothing.
		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, CreatedBefore: time.Now().Add(time.Hour)})
		require.NoError(t, err, name)
		require.NotEmpty(t, res.Hits, "%s: a range that keeps every concept", name)
		assert.NotContains(t, only(res), fixtureBeta, "%s: the restriction holds inside a created range", name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, CreatedAfter: time.Now().Add(time.Hour)})
		require.NoError(t, err, name)
		assert.Empty(t, res.Hits, "%s: a range nothing was written in answers nothing", name)
	}

	// The same on a write: a foreign bundle answers as a slug that does not exist, text for text.
	put := func(slug string) error {
		_, _, err := svc.PutConcept(t.Context(), reader, slug, "x", "---\ntype: x\n---\nзапись\n")
		return err
	}
	err = put(fixtureBeta)
	require.ErrorIs(t, err, ErrNoBundle, "a write into a foreign bundle is not found: the restriction holds on writes too")
	assert.EqualError(t, put("no-such-bundle"), strings.Replace(err.Error(), fixtureBeta, "no-such-bundle", 1), "an unknown slug answers the same")
	require.NoError(t, put(fixtureAlpha), "and the token's own bundle is open to its writes")

	// The literal search (memory_grep) holds the same restriction: a line of the other bundle
	// never shows, and a foreign bundle reads as not found. Its needle's bounds are
	// refused before any request.
	found, err := svc.Grep(t.Context(), reader, fixtureAlpha, &GrepQuery{Needle: fixtureDeployRu})
	require.NoError(t, err)
	require.NotEmpty(t, found.Matches)
	for _, m := range found.Matches {
		assert.Equal(t, fixtureDeploy, m.Path, "a line of the token's bundle alone")
	}
	_, err = svc.Grep(t.Context(), reader, fixtureBeta, &GrepQuery{Needle: fixtureDeployRu})
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle reads as not found, like an unknown one")
	kept, err := svc.Grep(t.Context(), reader, fixtureAlpha, &GrepQuery{Needle: fixtureDeployRu, CreatedBefore: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	require.NotEmpty(t, kept.Matches, "a range that keeps every concept")
	for _, m := range kept.Matches {
		assert.Equal(t, fixtureDeploy, m.Path, "the restriction holds inside a created range")
	}
	none, err := svc.Grep(t.Context(), reader, fixtureAlpha, &GrepQuery{Needle: fixtureDeployRu, CreatedAfter: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	assert.Empty(t, none.Matches, "a range nothing was written in answers nothing")
	for _, needle := range []string{"", "ab\ncd", strings.Repeat("x", MaxNeedle+1)} {
		_, err = svc.Grep(t.Context(), reader, fixtureAlpha, &GrepQuery{Needle: needle})
		require.ErrorIs(t, err, ErrInvalidNeedle, "a needle of %d characters with a control character among them is refused", len(needle))
	}
	_, err = svc.Grep(t.Context(), reader, fixtureAlpha, &GrepQuery{Needle: fixtureDeployRu, Context: MaxGrepContext + 1})
	require.ErrorIs(t, err, ErrInvalidContext)
	_, err = svc.Grep(t.Context(), reader, "no-such-bundle", &GrepQuery{Needle: fixtureDeployRu})
	require.ErrorIs(t, err, ErrNoBundle)

	// The same with the reranker on, in both modes: the candidates come from the
	// filtered pool, so the reranker never sees a chunk of the other bundle. Every
	// other filter applies beside the restriction: a type, tags, deprecated on request.
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4}}
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureBeta, "tagged", "---\ntype: Playbook\ntags: [prod]\nstatus: deprecated\n---\nБета-деплой\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureAlpha, "tagged", "---\ntype: Playbook\ntags: [prod]\nstatus: deprecated\n---\nАльфа-деплой\n")
	require.NoError(t, err)
	fake.Err = nil
	_, err = svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)
	withRerank := New(svc.repo, fake, svc.logger, Config{Reranker: rr, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	for _, tc := range []struct {
		name string
		mode string
	}{
		{ModeHybrid + rerankSuffix, ""},
		{ModeVector + rerankSuffix, ModeVector},
		{modeFTS + rerankSuffix, ModeWord},
	} {
		name := tc.name
		fake.Err = nil
		base, _, _ := strings.Cut(name, "+")
		res, err := withRerank.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Limit: 50, IncludeNotCurrent: true, Type: "Playbook", Tags: []string{"prod"}, Mode: tc.mode})
		require.NoError(t, err, name)
		assert.True(t, strings.HasPrefix(res.Mode, base), "%s: got %s", name, res.Mode)
		assert.NotEmpty(t, only(res), "%s: the token's own deprecated, tagged Playbook is there", name)
		assert.NotContains(t, only(res), fixtureBeta, "%s: the other bundle's never appears", name)
		_, err = withRerank.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Bundle: fixtureBeta, IncludeNotCurrent: true})
		require.ErrorIs(t, err, ErrNoBundle, "%s: a foreign bundle named is not found", name)
		// The unrestricted writer sees both bundles' Playbooks, deprecated or not — and with
		// four candidates the reranker does run, on a pool that was filtered before it.
		res, err = withRerank.Search(t.Context(), writer, &Query{Text: fixtureDeployRu, Limit: 50, IncludeNotCurrent: true, Type: "Playbook", Mode: tc.mode})
		require.NoError(t, err, name)
		assert.Equal(t, name, res.Mode, "the reranker ran")
		assert.Len(t, res.Hits, 4, name)
		assert.ElementsMatch(t, []string{fixtureAlpha, fixtureAlpha, fixtureBeta, fixtureBeta}, only(res))
	}

	// A path prefix and a staleness filter hold beside the restriction in both modes: the prefix
	// leaves out every concept that is not under it, and a stale hit never takes a place among
	// the answer's — nor the other bundle's.
	for slug, text := range map[string]string{
		fixtureAlpha: "Альфа-деплой по-старому",
		fixtureBeta:  "Бета-деплой по-старому",
	} {
		_, _, err = svc.PutConcept(t.Context(), writer, slug, "facts/deploy-old", "---\ntype: Playbook\nstale_after: 2020-01-01\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	fake.Err = nil
	_, err = svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)
	paths := func(res *Result) []string {
		out := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			out = append(out, h.Path)
		}
		return out
	}
	for name, down := range map[string]bool{ModeVector: false, ftsMode: true} {
		fake.Err = nil
		if down {
			fake.Err = errors.New("provider down")
		}
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, PathPrefix: "facts/", Stale: store.StaleExclude})
		require.NoError(t, err, name)
		assert.Empty(t, res.Hits, "%s: every concept under the prefix is stale", name)
		assert.Positive(t, res.Filtered, "%s: the answer says how many the filter took out", name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, PathPrefix: "facts/", Stale: store.StaleOnly})
		require.NoError(t, err, name)
		assert.ElementsMatch(t, []string{"facts/deploy-old"}, paths(res), "%s: the token's stale concept alone", name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Stale: store.StaleOnly})
		require.NoError(t, err, name)
		assert.ElementsMatch(t, []string{"facts/deploy-old"}, paths(res), "%s: stale only, no prefix: still the token's alone", name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Stale: store.StaleExclude})
		require.NoError(t, err, name)
		assert.NotContains(t, paths(res), "facts/deploy-old", "%s: a stale hit is never answered", name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, PathPrefix: "nowhere/"})
		require.NoError(t, err, name)
		assert.Empty(t, res.Hits, "%s: a prefix nothing is under answers an empty page", name)
	}
	_, err = svc.Search(t.Context(), reader, &Query{Text: fixtureDeployRu, Stale: "sometimes"})
	require.ErrorIs(t, err, ErrInvalidStale)

	// The feed is a read like the others: with no bundle named the restricted token never
	// sees a change of the other bundle; a foreign bundle named is not found; its own narrows it.
	feed, err := svc.Changes(t.Context(), reader, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.NotEmpty(t, feed.Changes, "the token's own writes are changes")
	for _, c := range feed.Changes {
		assert.Equal(t, fixtureAlpha, c.Bundle, "no bundle named, still only the token's bundle")
	}
	_, err = svc.Changes(t.Context(), reader, new(int64(0)), fixtureBeta, 0)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle named reads as not found, like an unknown one")
	feed, err = svc.Changes(t.Context(), reader, new(int64(0)), fixtureAlpha, 0)
	require.NoError(t, err)
	require.NotEmpty(t, feed.Changes)
	for _, c := range feed.Changes {
		assert.Equal(t, fixtureAlpha, c.Bundle)
	}

	fake.Err = nil

	// The nearest words answer when the words find none — a query with its words one letter off — and the
	// answer says so. Their rows hold the restriction as the searches' do: asked by name, and as the hybrid's
	// answer when the provider fails. A word as written is still matched whole: the answer then is a search's,
	// and says nothing of a fallback.
	// The fallback reads the normalised words: the server turns them on by its configuration.
	svc.repo.SetNormalisedWords(true)
	for slug, text := range map[string]string{fixtureAlpha: "nightly backup of the vault", fixtureBeta: "nightly backup of the vault"} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, "backup", "---\ntype: Playbook\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	for _, tc := range []struct {
		name string
		mode string
		down bool
	}{
		{modeFTS, ModeWord, false},
		{"the hybrid, its provider down", "", true},
	} {
		fake.Err = nil
		if tc.down {
			fake.Err = errors.New("provider down")
		}
		res, err := svc.Search(t.Context(), reader, &Query{Text: "nightli backp", Mode: tc.mode})
		require.NoError(t, err, tc.name)
		require.Equal(t, FallbackSimilar, res.Similar, "%s: the answer names the fallback", tc.name)
		require.NotEmpty(t, res.Hits, tc.name)
		assert.True(t, res.LowConfidence, "%s: only the nearest words answered: read before trusting", tc.name)
		assert.NotContains(t, only(res), fixtureBeta, "%s: no bundle named, still only the token's bundle", tc.name)
		_, err = svc.Search(t.Context(), reader, &Query{Text: "nightli backp", Bundle: fixtureBeta, Mode: tc.mode})
		require.ErrorIs(t, err, ErrNoBundle, "%s: a foreign bundle reads as not found, like an unknown one", tc.name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: "nightli backp", Bundle: fixtureAlpha, Mode: tc.mode})
		require.NoError(t, err, tc.name)
		require.Len(t, res.Hits, 1, "%s: the token's bundle alone answers", tc.name)
		// A range nothing was written in answers nothing, and says no fallback: nothing was found.
		res, err = svc.Search(t.Context(), reader, &Query{Text: "nightli backp", CreatedAfter: time.Now().Add(time.Hour), Mode: tc.mode})
		require.NoError(t, err, tc.name)
		assert.Empty(t, res.Hits, "%s: a range nothing was written in answers nothing", tc.name)
		assert.Empty(t, res.Similar, "%s: and names no fallback", tc.name)
		res, err = svc.Search(t.Context(), reader, &Query{Text: "ansible", Mode: tc.mode})
		require.NoError(t, err, tc.name)
		require.NotEmpty(t, res.Hits, "%s: a word as written is found by the words", tc.name)
		assert.Empty(t, res.Similar, "%s: a search's answer names no fallback", tc.name)
	}
	// The mark follows the hits: an answer of the nearest words that the stale filter empties is an empty answer,
	// and names no fallback. The stale concept holds a word no other concept holds, so it is the fallback's one hit.
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureAlpha, "stale", "---\ntype: Playbook\nstale_after: 2020-01-01\n---\nthe zorblax protocol of the vault\n")
	require.NoError(t, err)
	res, err := svc.Search(t.Context(), reader, &Query{Text: "zorblak", Mode: ModeWord})
	require.NoError(t, err)
	require.Equal(t, FallbackSimilar, res.Similar, "before the filter the nearest words answer")
	require.Len(t, res.Hits, 1)
	res, err = svc.Search(t.Context(), reader, &Query{Text: "zorblak", Mode: ModeWord, Stale: store.StaleExclude})
	require.NoError(t, err)
	assert.Empty(t, res.Hits, "the stale concept is the fallback's one hit, and the filter takes it")
	assert.Empty(t, res.Similar, "an empty answer names no fallback")
	fake.Err = nil
}

// Export writes through an os.Root: a symbolic link left in the destination
// cannot direct a write outside it.
func TestExportRefusesASymlinkOutOfTheDirectory(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "sub/x", "---\ntype: Playbook\n---\nтекст\n")
	require.NoError(t, err)

	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	out := filepath.Join(base, "out")
	for _, d := range []string{outside, out} {
		require.NoError(t, os.MkdirAll(d, 0o750))
	}
	require.NoError(t, os.Symlink(outside, filepath.Join(out, "sub")))

	// The directory holds an entry: the rule refuses it before any write
	// (overwrite off). With overwrite on, the link is still refused — never
	// followed — by the root every file is written through.
	_, err = svc.ExportBundle(t.Context(), "kb", out, false)
	require.ErrorIs(t, err, ErrDirNotEmpty)
	_, err = svc.ExportBundle(t.Context(), "kb", out, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "path escapes", "the link out of the directory is refused, not followed")
	_, statErr := os.Stat(filepath.Join(outside, "x.md"))
	assert.True(t, os.IsNotExist(statErr), "nothing was written outside the directory")
}

// fakeReranker stands in for a cross-encoder: it ranks the candidates in the
// order it was given, with descending scores, or fails.
type fakeReranker struct {
	err   error
	order []int
	seen  int
	calls int      // how many times it was asked
	texts []string // what it was last given
}

func (f *fakeReranker) Name() string { return "fake-reranker" }

func (f *fakeReranker) Rerank(_ context.Context, _ string, texts []string) ([]rerank.Score, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	f.seen = len(texts)
	f.texts = texts
	out := make([]rerank.Score, 0, len(f.order))
	for rank, idx := range f.order {
		if idx < len(texts) {
			out = append(out, rerank.Score{Index: idx, Value: 0.9 - float32(rank)*0.1})
		}
	}
	return out, nil
}

// The reranker orders the candidates and its scores are the answer's; when it fails
// the search order stands and the answer says why; a floor drops the weak ones.
func TestSearchWithReranker(t *testing.T) {
	client := teststore.Store(t)
	fake := embedtest.NewFake(store.VectorDim)
	rr := &fakeReranker{order: []int{2, 0, 1}}
	svc := New(client, fake, slog.New(slog.DiscardHandler),
		Config{Reranker: rr, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	writer := token(t, svc, store.ScopeWrite)
	for path, text := range map[string]string{"a": fixtureAlpha, "b": fixtureBeta, "c": "gamma"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, modeVectorRerank, res.Mode)
	assert.Equal(t, "fake-reranker", res.Reranker)
	assert.False(t, res.LowConfidence)
	require.Len(t, res.Hits, 3)
	assert.Equal(t, 3, rr.seen, "the reranker saw every candidate")
	for i := 1; i < len(res.Hits); i++ {
		assert.GreaterOrEqual(t, res.Hits[i-1].Score, res.Hits[i].Score, "scores are the reranker's and descend")
	}
	assert.InDelta(t, 0.9, res.Hits[0].Score, 1e-6)

	// A failing reranker is a fallback, not a failure: the vector order with
	// the lexical pass, and the reason in the answer.
	down := &fakeReranker{err: errors.New("provider down")}
	svc = New(client, fake, slog.New(slog.DiscardHandler), Config{Reranker: down, RerankWords: true, RerankVector: true})
	res, err = svc.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, ModeVector, res.Mode)
	assert.Contains(t, res.Fallback, "reranker failed")
	assert.Contains(t, res.Fallback, "provider down")
	require.Len(t, res.Hits, 3)

	// A floor drops what the reranker deems barely relevant.
	floored := New(client, fake, slog.New(slog.DiscardHandler),
		Config{Reranker: &fakeReranker{order: []int{0, 1, 2}}, RerankMinScore: 0.85, RerankWords: true, RerankVector: true})
	res, err = floored.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "only the 0.9 survives the 0.85 floor")

	// Full-text mode gets reranked too.
	fake.Err = errors.New("embeddings down")
	svc = New(client, fake, slog.New(slog.DiscardHandler), Config{Reranker: &fakeReranker{order: []int{1, 0, 2}}, RerankWords: true, RerankVector: true})
	res, err = svc.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5})
	require.NoError(t, err)
	require.Len(t, res.Hits, 3, "full-text finds all three, then the reranker orders them")
	assert.Equal(t, "fts+rerank", res.Mode)
	fake.Err = nil
}

// A put replaces its own links: a link into a path that is not there yet waits — no edge
// to nothing — and the write that creates that path relinks the sources that named it; a
// write that moves a link of its own replaces it at once. The neighbours of nobody else move.
func TestAPutReplacesItsOwnLinks(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	// a links to b, who is not there: the edge waits.
	_, _, err := svc.PutConcept(ctx, writer, "kb", "notes/a", "---\ntype: Note\n---\n# A\n\nSee [b](b.md).\n")
	require.NoError(t, err)
	a := mustGet(t, svc, writer, "kb", "notes/a")
	assert.Empty(t, a.Neighbors, "nothing to link to yet")

	// b lands: a's link to it is written with b's own put.
	_, _, err = svc.PutConcept(ctx, writer, "kb", notePathB, "---\ntype: Note\n---\n# B\n\nB.\n")
	require.NoError(t, err)
	a = mustGet(t, svc, writer, "kb", "notes/a")
	require.Len(t, a.Neighbors, 1)
	assert.Equal(t, notePathB, a.Neighbors[0].Path)
	assert.True(t, a.Neighbors[0].Out)

	// b changes: the edge stands once.
	_, _, err = svc.PutConcept(ctx, writer, "kb", notePathB, "---\ntype: Note\n---\n# B\n\nB, changed.\n")
	require.NoError(t, err)
	a = mustGet(t, svc, writer, "kb", "notes/a")
	require.Len(t, a.Neighbors, 1, "one edge, however many writes of b")

	// a moves its link to c: its own links, replaced at once.
	_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/c", "---\ntype: Note\n---\n# C\n\nC.\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/a", "---\ntype: Note\n---\n# A\n\nSee [c](c.md) instead.\n")
	require.NoError(t, err)
	a = mustGet(t, svc, writer, "kb", "notes/a")
	require.Len(t, a.Neighbors, 1)
	assert.Equal(t, "notes/c", a.Neighbors[0].Path)
}

// What stands under a key's line goes with it: the indented lines of a block value and the items of an
// indentless sequence are removed or replaced with the header, never left to read as the key above's value.
func TestSetFrontmatterKeysTakesWhatStandsUnderTheKey(t *testing.T) {
	const block = "---\ntype: Task\nstatus: open\nx-capsa-receipt: declined\nx-capsa-receipt-reason: |-\n  one\n  two\nx-capsa-assign: bob\n---\nbody\n"
	got, err := setFrontmatterKeys(block, map[string]string{okf.ReceiptReasonKey: "one line"})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\nstatus: open\nx-capsa-receipt: declined\nx-capsa-receipt-reason: one line\nx-capsa-assign: bob\n---\nbody\n", got,
		"a block value replaced: its continuation lines go with its header")
	got, err = setFrontmatterKeys(block, map[string]string{okf.ReceiptReasonKey: ""})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\nstatus: open\nx-capsa-receipt: declined\nx-capsa-assign: bob\n---\nbody\n", got,
		"a block value removed: the same")
	const list = "---\ntype: Task\nstatus: open\nx-capsa-depends-on:\n- a.md\n- b.md\nx-capsa-assign: bob\n---\nbody\n"
	got, err = setFrontmatterKeys(list, map[string]string{okf.DependsOnKey: ""})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\nstatus: open\nx-capsa-assign: bob\n---\nbody\n", got, "an indentless sequence goes with its key")
}
