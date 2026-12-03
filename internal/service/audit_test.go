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
)

// refuseAudit makes the audit log refuse the rows of the given actions — the
// way a broken log would, but deterministically, through a constraint.
func refuseAudit(t *testing.T, pool *pgxpool.Pool, actions ...string) {
	t.Helper()
	literals := make([]string, len(actions))
	for i, a := range actions {
		literals[i] = "'" + strings.ReplaceAll(a, "'", "''") + "'"
	}
	_, err := pool.Exec(context.Background(),
		`ALTER TABLE memory_audit_log ADD CONSTRAINT refuse_audit CHECK (action NOT IN (`+strings.Join(literals, ", ")+`))`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `ALTER TABLE memory_audit_log DROP CONSTRAINT refuse_audit`)
	})
}

// The audit policy of the service: a write that happened is reported as done
// when its audit row fails, and the failure is logged with identifiers only.
// Half the writes used to fail their request after the write had landed (a
// deleted bundle, an import, a revoked token, a lint fix answered as an
// error), and the other half dropped the failure without a word.
func TestAuditFailureKeepsTheWriteAndIsLogged(t *testing.T) {
	var logs bytes.Buffer
	pool := testdb.New(t)
	svc := New(store.New(pool), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	refused := []string{"concept.put", "episode.remember", "bundle.create", "bundle.delete", "bundle.import",
		"token.create", "token.revoke", "bundle.lint_fix", "task.create", "task.claim", "task.complete", "skill.put"}
	refuseAudit(t, pool, refused...)
	const marker = "AUDIT-6f0c2b1e-content-never-in-a-log-line"

	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	v, created, err := svc.PutConcept(t.Context(), writer, "kb", "notes/x", "---\ntype: Note\ntitle: "+marker+"\n---\n"+marker+"\n")
	require.NoError(t, err, "the concept is stored although its audit row was refused")
	assert.True(t, created)
	assert.Equal(t, v.Version, mustGet(t, svc, writer, "kb", "notes/x").Version)
	id, err := svc.Remember(t.Context(), writer, "kb", marker)
	require.NoError(t, err)
	assert.Positive(t, id)

	task, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: marker + " title"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), writer, "kb", task.Path, "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), writer, "kb", task.Path, "")
	require.NoError(t, err)

	skill, _, err := svc.PutSkill(t.Context(), token(t, svc, store.ScopeSkills), "kb", "deploy", marker+" description", marker, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, skill.Version)

	_, err = svc.CreateBundle(t.Context(), "admin", "made", "", "")
	require.NoError(t, err)
	require.NoError(t, svc.DeleteBundle(t.Context(), "admin", "made"))
	_, err = svc.bundle(t.Context(), "made")
	assert.ErrorIs(t, err, ErrNoBundle, "deleted, whatever became of its audit row")

	root := writeFiles(t, map[string]string{"a.md": "---\ntype: Note\ntitle: " + marker + "\n---\n" + marker + "\n"})
	st, err := svc.ImportBundle(t.Context(), "import", root, "imported", false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Created)

	plaintext, tok, err := svc.CreateToken(t.Context(), "admin", "agent", nil, nil)
	require.NoError(t, err, "a token whose audit row failed is still returned: its plaintext exists once")
	require.NoError(t, svc.RevokeToken(t.Context(), "admin", tok.ID))
	_, err = svc.Authenticate(t.Context(), plaintext)
	assert.ErrorIs(t, err, ErrForbidden, "revoked")

	_, fixed, err := svc.FixBundle(t.Context(), writer, "imported", true)
	require.NoError(t, err, "a lint fix whose audit row failed still stored its versions")
	require.Len(t, fixed, 1, "the description the Note lacks")

	// Every refused row left a warning with the identifiers of the write and
	// the database's code — and nothing of the content.
	out := logs.String()
	for _, action := range refused {
		assert.Contains(t, out, "action="+action, "the failed audit row of %s is logged", action)
	}
	assert.Contains(t, out, "path=notes/x")
	assert.Contains(t, out, "code=23514", "check_violation, named by its code: the message would echo the row")
	assert.NotContains(t, out, marker, "content never reaches a log line")
	assert.NotContains(t, out, plaintext, "a token plaintext never reaches a log line")
}

// When the audit log works, every write has its row — and nothing is logged.
func TestAuditRowsAreWritten(t *testing.T) {
	var logs bytes.Buffer
	pool := testdb.New(t)
	svc := New(store.New(pool), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/x", "---\ntype: Note\n---\ntext\n")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), writer, "kb", "a note")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "made", "", "")
	require.NoError(t, err)
	require.NoError(t, svc.DeleteBundle(t.Context(), "admin", "made"))
	root := writeFiles(t, map[string]string{"a.md": "---\ntype: Note\n---\ntext\n"})
	_, err = svc.ImportBundle(t.Context(), "import", root, "imported", false, false)
	require.NoError(t, err)
	_, fixed, err := svc.FixBundleAs(t.Context(), "cli:lint", "imported", true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	_, tok, err := svc.CreateToken(t.Context(), "admin", "agent", nil, nil)
	require.NoError(t, err)
	require.NoError(t, svc.RevokeToken(t.Context(), "admin", tok.ID))
	audit, err := svc.RecentAudit(t.Context(), 100)
	require.NoError(t, err)
	actions := map[string]int{}
	for _, a := range audit {
		actions[a.Action]++
	}
	assert.Equal(t, map[string]int{"token.create": 2, "concept.put": 2, "episode.remember": 1, "bundle.create": 1,
		"bundle.delete": 1, "bundle.import": 1, "bundle.lint_fix": 1, "token.revoke": 1}, actions,
		"a lint fix is a bundle.lint_fix row and the concept.put of each concept it stored")
	assert.NotContains(t, logs.String(), "audit row not written")
	assert.Equal(t, "cli:lint", mustAudit(t, svc.repo, "bundle.lint_fix", "").Actor)
}
