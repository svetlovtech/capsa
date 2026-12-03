package service

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// refuseAudit makes the audit log refuse the rows of the given actions — the
// way a broken log would, but deterministically, through a constraint on new
// rows (NOT VALID: the rows already there stay).
func refuseAudit(t *testing.T, pool *pgxpool.Pool, actions ...string) {
	t.Helper()
	literals := make([]string, len(actions))
	for i, a := range actions {
		literals[i] = "'" + strings.ReplaceAll(a, "'", "''") + "'"
	}
	_, err := pool.Exec(context.Background(),
		`ALTER TABLE memory_audit_log ADD CONSTRAINT refuse_audit CHECK (action NOT IN (`+strings.Join(literals, ", ")+`)) NOT VALID`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `ALTER TABLE memory_audit_log DROP CONSTRAINT refuse_audit`)
	})
}

// The audit policy of the whole service, decided with the change feed in
// mind (the feed reads the audit log): a write commits with its audit row
// or not at all. The row is written in the write's own transaction, so when
// it cannot be written the write does not happen and the caller is told —
// nothing half-landed, no token minted without its record, no episode, no
// bundle, no task transition, no import. Before, half the writes failed
// their request after they had landed (a deleted bundle, an import, a
// revoked token, a lint fix answered as an error) and the other half dropped
// the failure without a word.
func TestAuditFailureTakesTheWriteBack(t *testing.T) {
	var logs bytes.Buffer
	pool := testdb.New(t)
	svc := New(store.New(pool), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeSkills) // minted while the log works
	_, err := svc.TaskCreate(t.Context(), writer, "tasks", TaskInput{Path: "tasks/a", Title: "a"})
	require.NoError(t, err)
	earlyPlain, early, err := svc.CreateToken(t.Context(), "admin", "early", nil, nil)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "early-bundle", "", "")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "import-target", "", "")
	require.NoError(t, err)
	earlyEpisode, err := svc.Remember(t.Context(), writer, "early-bundle", "a note remembered while the log works")
	require.NoError(t, err)
	const marker = "AUDIT-6f0c2b1e-content-never-in-a-log-line"

	refuseAudit(t, pool, "concept.put", "concept.edit", "concept.deprecate", "skill.put", "episode.remember", "episode.consolidate",
		"bundle.create", "bundle.delete", "bundle.import", "token.create", "token.revoke",
		"task.create", "task.claim", "task.complete", "task.fail", "task.release")

	// Concepts, skills, edits, episodes.
	_, created, err := svc.PutConcept(t.Context(), writer, "kb", "notes/x", "---\ntype: Note\n---\n"+marker+"\n")
	require.Error(t, err, "a concept is not stored without its row")
	assert.False(t, created)
	// The whole write went back: not even the bundle a first put creates is
	// there.
	_, err = svc.bundle(t.Context(), "kb")
	assert.ErrorIs(t, err, ErrNoBundle, "no empty bundle is left behind by a refused write")
	_, _, err = svc.PutConcept(t.Context(), writer, "early-bundle", "skills/s", "---\ntype: Skill\nname: s\ndescription: d\n---\n"+marker+"\n")
	require.Error(t, err, "a skill is not stored without its row")
	_, _, err = svc.EditConcept(t.Context(), writer, "early-bundle", "skills/s", &Edit{Section: "s", Append: true, Content: marker})
	require.Error(t, err, "no edit without its row")
	_, err = svc.Remember(t.Context(), writer, "early-bundle", marker)
	require.Error(t, err, "no episode without its row")
	episodes, err := svc.ListEpisodes(t.Context(), writer, "early-bundle", 10)
	require.NoError(t, err)
	assert.Len(t, episodes, 1, "the one remembered while the log worked, and no other")
	// A mark is a write too: its row refused, the episode stays in the queue.
	_, err = svc.Consolidate(t.Context(), writer, "early-bundle", []int64{earlyEpisode}, OutcomeNoop, nil, "")
	require.Error(t, err, "no mark without its row")
	states, err := svc.Episodes(t.Context(), writer, "early-bundle", 10)
	require.NoError(t, err)
	require.Len(t, states.Episodes, 1)
	assert.Nil(t, states.Episodes[0].ConsolidatedAt, "the mark went back")

	// Tasks: every transition is its write's row.
	_, err = svc.TaskCreate(t.Context(), writer, "tasks", TaskInput{Title: "new"})
	require.Error(t, err)
	_, err = svc.ClaimTask(t.Context(), writer, "tasks", "tasks/a", "")
	require.Error(t, err, "the status write of a claim is refused")
	lease, has, err := svc.repo.GetTaskLease(t.Context(), mustID(t, svc, "tasks", "tasks/a"))
	require.NoError(t, err)
	assert.False(t, has, "the claim gave its lease back: %v", lease)
	assert.Equal(t, okf.TaskOpen, mustGet(t, svc, writer, "tasks", "tasks/a").Status)

	// Bundles: a creation, a deletion, an import.
	_, err = svc.CreateBundle(t.Context(), "admin", "made", "", "")
	require.Error(t, err)
	_, err = svc.bundle(t.Context(), "made")
	assert.ErrorIs(t, err, ErrNoBundle, "nothing was created")
	require.Error(t, svc.DeleteBundle(t.Context(), "admin", "early-bundle"), "a deletion is refused without its row")
	_, err = svc.bundle(t.Context(), "early-bundle")
	assert.NoError(t, err, "and the bundle stands")
	root := writeFiles(t, map[string]string{"a.md": "---\ntype: Note\ntitle: " + marker + "\n---\n" + marker + "\n"})
	_, err = svc.ImportBundle(t.Context(), "import", root, "import-target", false, false)
	require.Error(t, err, "an import is not stored without its row")
	concepts, err := svc.ListConcepts(t.Context(), writer, "import-target", "", false)
	require.NoError(t, err)
	assert.Empty(t, concepts, "and nothing of it half-landed: the whole import went back")

	// Tokens: not minted without a row; not revoked without one.
	before, err := svc.ListTokens(t.Context())
	require.NoError(t, err)
	_, _, err = svc.CreateToken(t.Context(), "admin", "agent", nil, nil)
	require.Error(t, err, "a token whose row cannot be written is not minted: its plaintext would exist once, unrecorded")
	after, err := svc.ListTokens(t.Context())
	require.NoError(t, err)
	assert.Len(t, after, len(before))
	// A revocation without its row does not happen: the token stays active.
	require.Error(t, svc.RevokeToken(t.Context(), "admin", early.ID))
	_, err = svc.Authenticate(t.Context(), earlyPlain)
	assert.NoError(t, err)

	// The refused row is the write's error, never a warning.
	assert.NotContains(t, logs.String(), "audit row not written")
	assert.NotContains(t, logs.String(), marker, "content never reaches a log line")
}

// The one row that is a note rather than the record of a change — the lint
// run's summary, when every fixed concept has its own row in its own write —
// is best-effort: the run stands, and the failure is logged with
// identifiers only.
func TestAuditFailureOfALintRunSummaryIsLogged(t *testing.T) {
	var logs bytes.Buffer
	pool := testdb.New(t)
	svc := New(store.New(pool), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	const marker = "AUDIT-6f0c2b1e-content-never-in-a-log-line"
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/bare", "---\ntype: Note\n---\n# Bare\n\n"+marker+"\n")
	require.NoError(t, err)
	refuseAudit(t, pool, "bundle.lint_fix")

	_, fixed, err := svc.FixBundle(t.Context(), writer, "kb", true)
	require.NoError(t, err, "the run stands: each concept has its row in its own write")
	require.Len(t, fixed, 1)
	assert.Equal(t, 2, mustGet(t, svc, writer, "kb", "notes/bare").Version)
	assert.NotNil(t, auditOf(auditEntries(t, svc.repo), "concept.put", "notes/bare"), "the change's own row")
	assert.Nil(t, auditOf(auditEntries(t, svc.repo), "bundle.lint_fix", ""), "the summary is not there")
	assert.Contains(t, logs.String(), "action=bundle.lint_fix", "and the failure is logged")
	assert.NotContains(t, logs.String(), marker, "content never reaches a log line")
}

// When the audit log works, every write has its row — one per write, named
// for what the write is — and nothing is logged.
func TestAuditRowsAreWritten(t *testing.T) {
	var logs bytes.Buffer
	pool := testdb.New(t)
	svc := New(store.New(pool), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeSkills)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/x", "---\ntype: Note\n---\ntext\n")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), writer, "kb", "a note")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "made", "", "")
	require.NoError(t, err)
	root := writeFiles(t, map[string]string{"a.md": "---\ntype: Note\n---\ntext\n"})
	_, err = svc.ImportBundle(t.Context(), "import", root, "imported", false, false)
	require.NoError(t, err)
	_, fixed, err := svc.FixBundleAs(t.Context(), "cli:lint", "imported", true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	_, tok, err := svc.CreateToken(t.Context(), "admin", "agent", nil, nil)
	require.NoError(t, err)
	require.NoError(t, svc.RevokeToken(t.Context(), "admin", tok.ID))
	require.NoError(t, svc.DeleteBundle(t.Context(), "admin", "made"))
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: "tasks/t", Title: "t"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), writer, "kb", "tasks/t", "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), writer, "kb", "tasks/t", "")
	require.NoError(t, err)
	audit, err := svc.RecentAudit(t.Context(), 100)
	require.NoError(t, err)
	actions := map[string]int{}
	for _, a := range audit {
		actions[a.Action]++
	}
	assert.Equal(t, map[string]int{"token.create": 2, "concept.put": 2, "episode.remember": 1, "bundle.create": 1,
		"bundle.delete": 1, "bundle.import": 1, "bundle.lint_fix": 1, "token.revoke": 1,
		"task.create": 1, "task.claim": 1, "task.complete": 1}, actions,
		"one row per write, named for what the write is: the lint fix is its concept.put plus the run's summary")
	assert.NotContains(t, logs.String(), "audit row not written")
	assert.Equal(t, "cli:lint", mustAudit(t, svc.repo, "bundle.lint_fix", "").Actor)
	assert.Equal(t, float64(3), mustKey(t, mustAudit(t, svc.repo, "task.complete", "tasks/t").Detail, "version"),
		"a transition's row carries the version after it")
	assert.Equal(t, "made", mustKey(t, mustAudit(t, svc.repo, "bundle.delete", "made").Detail, "slug"),
		"a deleted bundle's row names it: the bundle row is gone")
}

// mustID is the id of a concept of a bundle, straight from the repository.
func mustID(t *testing.T, svc *Service, slug, conceptPath string) int64 {
	t.Helper()
	b, err := svc.bundle(t.Context(), slug)
	require.NoError(t, err)
	c, err := svc.repo.GetConcept(t.Context(), b.ID, conceptPath)
	require.NoError(t, err)
	return c.ID
}
