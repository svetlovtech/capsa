package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// columnsHolding lists every text, varchar, jsonb and json column of the
// memory_* tables that hold needle somewhere — read from the database's
// catalogue, so the answer depends on no list of the code — as
// "table.column".
func columnsHolding(t *testing.T, pool *pgxpool.Pool, needle string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name LIKE 'memory\_%'
		  AND data_type IN ('text', 'character varying', 'jsonb', 'json')
		ORDER BY 1, 2`)
	require.NoError(t, err)
	var cols [][2]string
	for rows.Next() {
		var c [2]string
		require.NoError(t, rows.Scan(&c[0], &c[1]))
		cols = append(cols, c)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, cols)
	var found []string
	for _, col := range cols {
		var n int
		require.NoError(t, pool.QueryRow(t.Context(),
			`SELECT count(*) FROM `+pgx.Identifier{col[0]}.Sanitize()+` WHERE `+pgx.Identifier{col[1]}.Sanitize()+`::text LIKE $1`,
			"%"+needle+"%").Scan(&n))
		if n > 0 {
			found = append(found, col[0]+"."+col[1])
		}
	}
	return found
}

// Content stays in the content columns. A marker written through the
// service's write paths — a put, an edit, a lint fix that takes a title from
// a heading, a skill with its files, a task and the reason it failed for, a
// remembered episode, a logged search — is in the database as written, and
// in no column that is not a content column: not in the audit log's detail,
// not in a path, a tag, a status or a lease.
//
// Until 0.2.0 four tests here proved the stronger "nowhere in plaintext" of
// sealing (journal 020). What they protected is this: no content outside the
// content columns, where a listing, a feed or a log would show it.
func TestContentStaysInContentColumns(t *testing.T) {
	const marker = "CANARY-6e0f4b21-service-content"
	pool := testdb.New(t)
	svc := New(store.New(pool), embed.NewFake(1024), slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeSkills, store.ScopeAdmin) // the fixture stores a verified file: an admin's to store
	ctx := t.Context()

	// A put, an edit, and the linter's fix.
	_, _, err := svc.PutConcept(ctx, writer, "kb", "notes/bare",
		"---\ntype: Note\ndescription: "+marker+" description\n---\n# "+marker+" heading\n\n"+marker+" body\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "kb", "skills/legacy",
		"---\ntype: Skill\nname: legacy\ntitle: legacy\ndescription: "+marker+" skill description\nverified: { by: human:a, at: 2026-01-01T00:00:00Z }\n---\n## Steps\n\n"+marker+" skill body\n")
	require.NoError(t, err)
	_, changed, err := svc.EditConcept(ctx, writer, "kb", "notes/bare", &Edit{Section: marker + " heading", Content: marker + " new text"})
	require.NoError(t, err)
	require.True(t, changed)
	_, changed, err = svc.EditConcept(ctx, writer, "kb", "skills/legacy", &Edit{Section: "Steps", Content: marker + " new skill text"})
	require.NoError(t, err)
	require.True(t, changed)
	_, fixed, err := svc.FixBundle(ctx, writer, "kb", true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	require.Contains(t, mustGet(t, svc, writer, "kb", "notes/bare").Content, "title: "+marker+" heading")

	// A skill with its files.
	sk := token(t, svc, store.ScopeSkills)
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", "When to use "+marker, marker+" body", []SkillFileInput{
		skillFile("references/notes.md", marker+" reference"),
		skillFile("scripts/run.sh", "#!/bin/sh\necho "+marker+"\n"),
	}, 0)
	require.NoError(t, err)

	// A task, and the reason it failed for.
	v, err := svc.TaskCreate(ctx, writer, "kb", TaskInput{Title: marker + " title", Description: marker + " description", Body: marker + " body"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(ctx, writer, "kb", v.Path, "")
	require.NoError(t, err)
	_, err = svc.FailTask(ctx, writer, "kb", v.Path, "", marker+" reason")
	require.NoError(t, err)

	// An episode, and a search whose query is logged.
	_, err = svc.Remember(ctx, writer, "kb", marker+" episode")
	require.NoError(t, err)
	_, err = svc.Search(ctx, writer, &Query{Text: marker + " new text", Bundle: "kb"})
	require.NoError(t, err)

	// Where it all landed: every content column, and no other — the list of
	// content columns is the store's, and the columns that hold the marker
	// come from the database's catalogue.
	assert.ElementsMatch(t, store.ContentColumns(), columnsHolding(t, pool, marker))
	// And it reads back whole through the service.
	got := mustGet(t, svc, writer, "kb", v.Path)
	assert.Contains(t, got.Content, marker+" reason")
	assert.Equal(t, marker+" title", got.Title)
	file, err := svc.GetSkillFile(ctx, sk, "kb", "deploy", "scripts/run.sh")
	require.NoError(t, err)
	assert.Equal(t, "#!/bin/sh\necho "+marker+"\n", file.Content)
}
