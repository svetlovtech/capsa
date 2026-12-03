package service

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// sealedService is a service over a sealed repository: what goes in through
// a tool comes out through a tool, and nothing of it is in the database. The
// test ends with assertNoPlaintext(t, pool, marker).
func sealedService(t *testing.T, provider embed.Provider) (*Service, *store.Repo, *pgxpool.Pool) {
	t.Helper()
	key := sha256.Sum256([]byte("service sealed key"))
	box, err := store.NewBox(key[:])
	require.NoError(t, err)
	pool := testdb.New(t)
	repo := store.New(pool)
	repo.SetBox(box)
	svc := New(repo, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	return svc, repo, pool
}

// memory_search on a sealed instance answers in plaintext: the chunk, and
// the concept's title and description that come from the sealed row.
func TestSealedSearchAnswersPlaintext(t *testing.T) {
	fake := embed.NewFake(1024)
	svc, _, pool := sealedService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "sealed", "conventions/deploy", `---
type: Playbook
title: SEALED-deploy-flow
description: SEALED-Как деплоится
---
## Deploy

SEALED-Прямой SSH запрещён, всё деплоится ansible'ом.
`)
	require.NoError(t, err)

	res, err := svc.Search(t.Context(), writer, &Query{Text: "деплой ansible", Bundle: "sealed"})
	require.NoError(t, err)
	require.Equal(t, "vector", res.Mode)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "SEALED-deploy-flow", res.Hits[0].Title)
	assert.Equal(t, "SEALED-Как деплоится", res.Hits[0].Description)
	assert.Contains(t, res.Hits[0].Text, "ansible")
	for _, v := range []string{res.Hits[0].Title, res.Hits[0].Description, res.Hits[0].Heading, res.Hits[0].Text} {
		assert.NotContains(t, v, "enc1:", "no ciphertext reaches a caller")
	}
	assertNoPlaintext(t, pool, "SEALED-")
}

// The write paths that arrived with the edit and the linter's fix store their
// content sealed on a sealed instance — the edited section, the title a fix
// takes from a heading, the generation stamp — and their audit rows hold
// identifiers only: the heading's position, never its text or the section's.
func TestSealedEditAndLintFix(t *testing.T) {
	fake := embed.NewFake(1024)
	svc, repo, pool := sealedService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeSkills, store.ScopeAdmin) // the fixture stores a verified file: an admin's to store
	const marker = "SEALED-EDIT-4b2f"
	_, _, err := svc.PutConcept(t.Context(), writer, "sealed", "notes/bare",
		"---\ntype: Note\ndescription: "+marker+" description\n---\n# "+marker+" heading\n\n"+marker+" body\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "sealed", "skills/legacy",
		"---\ntype: Skill\nname: legacy\ntitle: legacy\ndescription: d\nverified: { by: human:a, at: 2026-01-01T00:00:00Z }\n---\n## Steps\n\n"+marker+" skill body\n")
	require.NoError(t, err)

	// An edit of the Note, and one of the Skill (the stamp lands in its
	// frontmatter, sealed with the rest).
	v, changed, err := svc.EditConcept(t.Context(), writer, "sealed", "notes/bare", &Edit{Section: marker + " heading", Content: marker + " new text"})
	require.NoError(t, err)
	require.True(t, changed)
	assert.Contains(t, v.Content, marker+" new text")
	skill, changed, err := svc.EditConcept(t.Context(), writer, "sealed", "skills/legacy", &Edit{Section: "Steps", Content: marker + " new skill text"})
	require.NoError(t, err)
	require.True(t, changed)
	assert.Equal(t, okf.TrustUnverified, skill.TrustTier, "the stamp made the file's verification older than its generation")
	assert.Contains(t, skill.Content, "generated:")

	// The linter's fix: the Note has no title; the fix takes its heading.
	_, fixed, err := svc.FixBundle(t.Context(), writer, "sealed", true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	assert.Contains(t, mustGet(t, svc, writer, "sealed", "notes/bare").Content, "title: "+marker+" heading")

	// A search finds it, in plaintext, and logs its query sealed.
	res, err := svc.Search(t.Context(), writer, &Query{Text: marker + " new text", Bundle: "sealed", Limit: 1})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "notes/bare", res.Hits[0].Path)
	assert.Equal(t, marker+" heading", res.Hits[0].Title, "the title the fix took from the heading, in plaintext")

	// Nothing of it is in the database, the audit log included: the rows
	// say which heading position was edited, never its text.
	assertNoPlaintext(t, pool, "SEALED-")
	for _, a := range auditEntries(t, repo) {
		assert.NotContains(t, string(a.Detail), marker, "%s of %s", a.Action, a.Path)
	}
	row := mustAudit(t, repo, "concept.edit", "notes/bare")
	assert.Equal(t, "replace", mustKey(t, row.Detail, "op"))
	assert.Equal(t, float64(1), mustKey(t, row.Detail, "heading"))
}

// A sealed instance with no embedding provider cannot search by meaning:
// the vectors are never made and the full-text index is empty for sealed
// content by design. The search used to answer an empty page with
// low_confidence false — "no such knowledge" — where the truth is that the
// instance cannot look. It says so now: the reason names both halves, and
// the answer is flagged. The message carries no content and no query.
func TestSealedSearchWithoutAProviderSaysSo(t *testing.T) {
	const marker = "SEALED-BLIND-7c1a"
	svc, _, pool := sealedService(t, nil)
	writer := token(t, svc, store.ScopeWrite, store.ScopeRead)
	_, _, err := svc.PutConcept(t.Context(), writer, "sealed", "notes/a", "---\ntype: Note\ntitle: "+marker+"\n---\n"+marker+" words\n")
	require.NoError(t, err)
	assertNoPlaintext(t, pool, marker)

	res, err := svc.Search(t.Context(), writer, &Query{Text: marker + " words", Bundle: "sealed"})
	require.NoError(t, err)
	assert.Empty(t, res.Hits, "nothing can be found: no vector, no full-text index")
	assert.Equal(t, "fts", res.Mode)
	assert.Equal(t, "no embedding provider is configured, and sealed content has no full-text index: search by meaning is off", res.Fallback)
	assert.True(t, res.LowConfidence, "the answer is flagged: it may have nothing behind it")
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), marker, "no content and no query in the answer's reason")
	assert.Contains(t, string(raw), `"low_confidence":true`)

	// The same content with a provider: found by its vector, no reason.
	withProvider, _, _ := sealedService(t, embed.NewFake(1024))
	_, _, err = withProvider.PutConcept(t.Context(), writer, "sealed", "notes/a", "---\ntype: Note\ntitle: "+marker+"\n---\n"+marker+" words\n")
	require.NoError(t, err)
	res, err = withProvider.Search(t.Context(), writer, &Query{Text: marker + " words", Bundle: "sealed"})
	require.NoError(t, err)
	assert.Equal(t, "vector", res.Mode)
	assert.Empty(t, res.Fallback)
	require.Len(t, res.Hits, 1)

	// Unsealed with no provider: the full-text index does the search, and
	// the reason says only that there is no provider.
	plain, _ := newService(t, nil)
	_, _, err = plain.PutConcept(t.Context(), writer, "kb", "notes/a", "---\ntype: Note\n---\n"+marker+" words\n")
	require.NoError(t, err)
	res, err = plain.Search(t.Context(), writer, &Query{Text: marker + " words", Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, "fts", res.Mode)
	assert.Equal(t, "no embedding provider configured", res.Fallback)
	assert.False(t, res.LowConfidence, "found by the full-text index: nothing is blind")
	require.Len(t, res.Hits, 1)
}
