package capsa

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// basesOn is how many databases a base's own has on the server.
func basesOn(ctx context.Context, t *testing.T, p *testdb.PG) int {
	t.Helper()
	var n int
	require.NoError(t, p.DB(t).QueryRowContext(ctx, `SELECT count(*) FROM pg_database WHERE datname LIKE 'b\_%'`).Scan(&n))
	return n
}

// A role that may make a database and is no superuser makes a base from a template it owns alone — the role of an
// installation on a server an administrator keeps. A template an administrator made from template0 and did not hand
// over is refused by the server when the role copies it: nothing is written. Handed over, the role brings it to the
// head itself and makes a base from it. The role logs in with no password: the server of PG_IMAGE and of PG_BIN
// trusts every local role.
func TestWithTheSettingOnARoleThatMayMakeADatabaseNeedsAHandedTemplate(t *testing.T) {
	p := doorDatabase(t)
	db := p.DB(t)
	ctx := t.Context()
	const maker = "capsa_base_maker"
	_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE ROLE "capsa_base_maker" LOGIN NOSUPERUSER CREATEDB NOCREATEROLE`)
	require.NoError(t, err)

	home, _, _, err := doorConfig(p.URL).NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	for _, grant := range []string{
		`GRANT ALL ON ALL TABLES IN SCHEMA public TO "capsa_base_maker"`,
		`GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "capsa_base_maker"`,
		`GRANT USAGE ON SCHEMA public TO "capsa_base_maker"`,
	} {
		_, err = db.ExecContext(ctx, grant)
		require.NoError(t, err)
	}
	// A role is dropped after what it owns and was granted: the databases of the bases and the template first, then
	// its grants in the home, then the role — or the server keeps it and the next run refuses to make it again.
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
		assert.NoError(t, err, "the template")
		_, err = db.ExecContext(context.Background(), `DROP OWNED BY "capsa_base_maker"`)
		assert.NoError(t, err, "the role's grants in the home")
		_, err = db.ExecContext(context.Background(), `DROP ROLE "capsa_base_maker"`)
		assert.NoError(t, err, "the role")
	})
	t.Cleanup(func() { dropDatabases(t, p, `b\_%`) })

	own, err := url.Parse(p.URL)
	require.NoError(t, err)
	own.User = url.User(maker)
	asRole := doorConfig(own.String())
	asRole.DatabasePerBase = true
	theirs, _, _, err := asRole.NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = theirs.Close() })
	svc, err := asRole.NewService(theirs, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })

	// An administrator's first statement, and the two an administrator runs in what it made: the template stands
	// empty of the schema, and it is the administrator's.
	require.NoError(t, home.CreateDatabase(ctx, store.TemplateDatabase, "template0"))
	template, err := postgres.InDatabase(p.URL, store.TemplateDatabase)
	require.NoError(t, err)
	require.NoError(t, postgres.CreateExtensions(ctx, template))
	before := basesOn(ctx, t, p)

	_, err = svc.CreateBundle(ctx, "agent", "as-the-role", "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "42501", "the server's refusal to copy a template the role does not own")
	_, err = home.GetBundle(ctx, "as-the-role")
	assert.ErrorIs(t, err, store.ErrNotFound, "the registry's row is taken back")
	assert.Equal(t, before, basesOn(ctx, t, p), "no database of a base is left")

	// Handed over, the role brings the template to the head itself: the tables of a base's copy are its own to write in.
	_, err = db.ExecContext(ctx, `ALTER DATABASE "capsa_template" OWNER TO "capsa_base_maker"`)
	require.NoError(t, err)
	logger, said := templateLog(t)
	asRole.EnsureTemplate(ctx, theirs, logger)
	assert.Empty(t, said.String(), "nothing stood in the way of the role")
	facts, state, err := InspectDatabase(ctx, template)
	require.NoError(t, err)
	assert.Equal(t, versions(t), state.Applied, "the head of the migrations, as the role")
	assert.Len(t, facts.Extensions, 2, "both extensions")

	b, err := svc.CreateBundle(ctx, "agent", "as-the-role", "", "")
	require.NoError(t, err)
	assert.Equal(t, store.DatabaseName(b.ID, b.Slug), b.Database)
	assert.Equal(t, before+1, basesOn(ctx, t, p))
	made, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	facts, state, err = InspectDatabase(ctx, made)
	require.NoError(t, err)
	assert.Equal(t, versions(t), state.Applied, "the base's database stands at the head")
	assert.Empty(t, state.Pending)
	assert.Len(t, facts.Extensions, 2, "both extensions")
}
