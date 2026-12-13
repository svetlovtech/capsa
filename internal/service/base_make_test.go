package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// baseOpener opens a database of the registry as the configuration does: the home's address with the database's name
// in its path, the store's own open on it.
func baseOpener(t *testing.T, dsn string) OpenDatabase {
	t.Helper()
	return func(_ context.Context, database string) (store.Store, error) {
		other, err := postgres.InDatabase(dsn, database)
		if err != nil {
			return nil, err
		}
		return teststore.StoreOnDSN(t, other), nil
	}
}

// standTemplate stands the template on the server of the home's database as capsa serve does: an empty database with
// both extensions, the ledger applied in it, and no store left open on it. The template is dropped when the test ends.
func standTemplate(t *testing.T, db *sql.DB, dsn string) {
	t.Helper()
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE DATABASE "capsa_template" TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	})
	require.NoError(t, postgres.CreateExtensions(ctx, mustInDatabase(t, dsn, store.TemplateDatabase)))
	template := teststore.StoreOnDSN(t, mustInDatabase(t, dsn, store.TemplateDatabase))
	require.NoError(t, template.Close())
}

// A base made with the setting on is made in a database of its own: the registry's row in the home names the
// database, the base's row in it names none, the database stands at the head of the ledger with both extensions, and
// the audit row bundle.create stands in both logs under one number, the home's next: the base's log starts above the
// home's head, and the base's next write takes one past it.
func TestABaseIsMadeInADatabaseOfItsOwn(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	standTemplate(t, db, dsn)
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)})
	// The home's log holds a row before the making: the making's stands above it.
	require.NoError(t, home.Audit(ctx, "", "cli:x", "token.create", "", "", json.RawMessage(`{}`)))

	b, err := svc.CreateBundle(ctx, "agent", "runet-notes", "Runet notes", "")
	require.NoError(t, err)
	name := store.DatabaseName(b.ID, "runet-notes")
	assert.Equal(t, name, b.Database, "the registry's row names the database: 31 runes of a-z, 0-9 and _")
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
	})

	st, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	own, err := st.GetBundle(ctx, "runet-notes")
	require.NoError(t, err, "the base's row stands in its own database")
	assert.Equal(t, b.ID, own.ID)
	assert.Equal(t, "Runet notes", own.Title, "the same data as the registry's row")
	assert.Empty(t, own.Database, "the row in the base's database names no database")

	ownDB, err := sql.Open("pgx", mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ownDB.Close() })
	var want, got, extensions int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&want))
	require.NoError(t, ownDB.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&got))
	assert.Equal(t, want, got, "the database stands at the head of the ledger")
	require.NoError(t, ownDB.QueryRowContext(ctx, `SELECT count(*) FROM pg_extension WHERE extname IN ('vector', 'pg_textsearch')`).Scan(&extensions))
	assert.Equal(t, 2, extensions)

	audit := mustAudit(t, home, "bundle.create", "runet-notes")
	assert.Contains(t, string(audit.Detail), `"database": `+strconv.Quote(name), "the audit row names the database")
	entries := auditEntries(t, st)
	require.Len(t, entries, 1, "the making's row is the first and only row of the base's own database")
	assert.Equal(t, audit.ID, entries[0].ID, "the same number in both logs: the home's next")
	assert.EqualValues(t, 2, audit.ID, "one past the home's head before the making")
	assert.Equal(t, audit.Action, entries[0].Action)
	assert.Equal(t, audit.Actor, entries[0].Actor)
	assert.JSONEq(t, string(audit.Detail), string(entries[0].Detail))

	// The base's next write stands one past the making's row; the home's next is its own.
	require.NoError(t, st.Audit(ctx, "", "agent", "concept.put", b.ID, "runet-notes/x", json.RawMessage(`{}`)))
	entries = auditEntries(t, st)
	require.Len(t, entries, 2)
	assert.EqualValues(t, 3, entries[0].ID, "the newest of the base's log, one past the making's row")
}

// A base in a database of its own is refused before anything is written when the role may not make a database, and
// when the template is missing: each refusal names what an administrator runs. A role that may not is the container's
// superuser's opposite: made here, it logs in with no password, as the server of the tests trusts every local role.
func TestABaseInItsOwnDatabaseIsRefusedBeforeItIsWritten(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	const limited = "capsa_base_limited"
	_, err := db.ExecContext(ctx, `CREATE ROLE "capsa_base_limited" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	for _, grant := range []string{
		`GRANT ALL ON ALL TABLES IN SCHEMA public TO "capsa_base_limited"`,
		`GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "capsa_base_limited"`,
		`GRANT USAGE ON SCHEMA public TO "capsa_base_limited"`,
	} {
		_, err = db.ExecContext(ctx, grant)
		require.NoError(t, err)
	}
	// What the role was granted names it: the grants go before the role does.
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP OWNED BY "capsa_base_limited"`)
		_, _ = db.ExecContext(context.Background(), `DROP ROLE "capsa_base_limited"`)
	})
	asRole, err := url.Parse(dsn)
	require.NoError(t, err)
	asRole.User = url.User(limited)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	refused := func(svc *Service, slug string, want error, said string) {
		t.Helper()
		_, err := svc.CreateBundle(ctx, "agent", slug, "", "")
		require.ErrorIs(t, err, want)
		assert.Contains(t, err.Error(), said)
		_, err = home.GetBundle(ctx, slug)
		assert.ErrorIs(t, err, store.ErrNotFound, "nothing is written in the home")
	}

	// The role may not make a database: the grant is named, and the template is not asked for.
	theirs := teststore.StoreOnDSN(t, asRole.String())
	refused(New(theirs, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)}),
		"refused-right", ErrNoCreatedB, "ALTER ROLE "+limited+" CREATEDB")

	// The template is missing: the three statements are named as they stand, and who runs which — the server lets a
	// role copy a template it owns.
	refused(New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)}),
		"refused-template", ErrNoTemplate, store.TemplateStatements)
	refused(New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)}),
		"refused-template-who", ErrNoTemplate, store.TemplateOwnership)
}

// With the setting off a base is made in the home, as every base was: its row names no database, no database is
// asked of the server, and its audit row bundle.create stands in the home's log alone, under the home's own next.
func TestABaseMadeWithTheSettingOffIsTheHomes(t *testing.T) {
	home, db, _ := teststore.StoreOnDB(t)
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	b, err := svc.CreateBundle(t.Context(), "agent", "runet-home", "", "")
	require.NoError(t, err)
	assert.Empty(t, b.Database)
	assert.Nil(t, svc.baseStores)
	var withDatabase int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM bundles WHERE database IS NOT NULL`).Scan(&withDatabase))
	assert.Zero(t, withDatabase)
	audit := mustAudit(t, home, "bundle.create", "runet-home")
	assert.EqualValues(t, 1, audit.ID, "the home's own next number: no second log is asked")
	assert.Equal(t, "agent", audit.Actor)
	assert.JSONEq(t, `{"slug": "runet-home"}`, string(audit.Detail))
	assert.Len(t, auditEntries(t, home), 1, "one row, in the home's log alone")
}

// A base a first write makes is made in a database of its own before the concept's request, and so is one an import
// makes: stored, never a draft, with its audit row in the home under the actor of the write. With the setting off both
// are the drafts they were: nothing stands in the home.
func TestABaseAFirstWriteMakesIsItsOwn(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	standTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)})

	b, err := svc.bundleForWrite(ctx, &store.Token{Name: "agent"}, "fresh-write")
	require.NoError(t, err)
	assert.False(t, fresh(b), "stored, not a draft")
	assert.Equal(t, store.DatabaseName(b.ID, b.Slug), b.Database)
	audit := mustAudit(t, home, "bundle.create", "fresh-write")
	assert.Equal(t, "agent", audit.Actor)

	m, written, err := svc.importTarget(ctx, "cli:import", "fresh-import", bundleRecord{Title: "Fresh", Description: "An import", Version: "0.3"}, nil)
	require.NoError(t, err)
	assert.False(t, written, "the making has a row of its own: the import's says what the import changed")
	assert.False(t, fresh(m))
	assert.Equal(t, "Fresh", m.Title, "the draft's data is the base's")
	audit = mustAudit(t, home, "bundle.create", "fresh-import")
	assert.Equal(t, "cli:import", audit.Actor)
	for _, made := range []*store.Bundle{b, m} {
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+made.Database+`" WITH (FORCE)`)
		})
	}

	off := New(home, nil, logger, Config{})
	d, err := off.bundleForWrite(ctx, &store.Token{Name: "agent"}, "draft-off")
	require.NoError(t, err)
	assert.True(t, fresh(d), "with the setting off a first write still meets a draft")
	d, _, err = off.importTarget(ctx, "cli:import", "draft-off", bundleRecord{Title: "Fresh", Version: "0.3"}, nil)
	require.NoError(t, err)
	assert.True(t, fresh(d))
	_, err = home.GetBundle(ctx, "draft-off")
	assert.ErrorIs(t, err, store.ErrNotFound, "nothing is written for a draft")
}
