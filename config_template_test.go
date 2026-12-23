package capsa

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// templateSessions says whether a session of the server holds the template: the server refuses a copy from a
// template another session holds.
func templateStands(t *testing.T, home store.Store) bool {
	t.Helper()
	stands, err := home.HasDatabase(t.Context(), store.TemplateDatabase)
	require.NoError(t, err)
	return stands
}

// templateOID is the template's identity on the server: the same one after a pass says the pass made none.
func templateOID(t *testing.T, p *testdb.PG) string {
	t.Helper()
	var oid string
	require.NoError(t, p.DB(t).QueryRowContext(t.Context(), `SELECT oid::text FROM pg_database WHERE datname = $1`, store.TemplateDatabase).Scan(&oid))
	return oid
}

// templateLog is a logger into a buffer: what the template's making says at the start.
func templateLog(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// The template a base's own database is made from stands at the head of the migrations when a base may live in a
// database of its own: a missing one is made at the start from template0, with both extensions, and left closed —
// a base is made from it at once; one that stands is opened, brought to the head and made none again; with the
// setting off nothing is asked. The template is dropped whatever the test ends with.
func TestTheTemplateStandsAtTheHeadOfTheMigrations(t *testing.T) {
	p := doorDatabase(t)
	drop := func() {
		_, err := p.DB(t).ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
		require.NoError(t, err)
	}
	drop()
	t.Cleanup(drop)

	t.Run("the setting off: nothing is asked", func(t *testing.T) {
		home, _, _, err := doorConfig(p.URL).NewStore(t.Context())
		require.NoError(t, err)
		t.Cleanup(func() { _ = home.Close() })
		logger, buf := templateLog(t)
		doorConfig(p.URL).EnsureTemplate(t.Context(), home, logger)
		assert.False(t, templateStands(t, home))
		assert.Empty(t, buf.String())
	})

	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	home, _, _, err := on.NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })

	t.Run("missing, it is made at the head and left closed", func(t *testing.T) {
		logger, buf := templateLog(t)
		on.EnsureTemplate(t.Context(), home, logger)
		assert.True(t, templateStands(t, home))
		assert.Empty(t, buf.String(), "nothing stood in the way")
		dsn, err := postgres.InDatabase(p.URL, store.TemplateDatabase)
		require.NoError(t, err)
		facts, state, err := InspectDatabase(t.Context(), dsn)
		require.NoError(t, err)
		assert.Equal(t, versions(t), state.Applied, "the head of the migrations")
		assert.Empty(t, state.Pending)
		assert.Len(t, facts.Extensions, 2, "both extensions")
		// A base is made from it at once: no session of the start holds the template.
		const made = "b_tpl_made_da1b528"
		require.NoError(t, home.CreateDatabase(t.Context(), made, store.TemplateDatabase))
		t.Cleanup(func() { _ = home.DropDatabase(context.Background(), made) })
	})

	t.Run("one that stands is brought to the head and made none again", func(t *testing.T) {
		before := templateOID(t, p)
		logger, buf := templateLog(t)
		on.EnsureTemplate(t.Context(), home, logger)
		assert.Equal(t, before, templateOID(t, p))
		assert.Empty(t, buf.String())
	})
}

// A role that may not make a database leaves the template missing: nothing fails at the start, and the one line
// names the role and the three statements an administrator runs. The role logs in with no password: the server of
// PG_IMAGE and of PG_BIN trusts every local role, as capsa's image is run for the tests.
func TestARoleThatMayNotLeavesTheTemplateMissing(t *testing.T) {
	p := doorDatabase(t)
	db := p.DB(t)
	_, err := db.ExecContext(t.Context(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	require.NoError(t, err)
	const limited = "capsa_tpl_limited"
	_, err = db.ExecContext(t.Context(), `CREATE ROLE "capsa_tpl_limited" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	// The home's schema stands before the role opens it: a role that may not create in the schema opens one at
	// the head.
	home, _, _, err := doorConfig(p.URL).NewStore(t.Context())
	require.NoError(t, err)
	require.NoError(t, home.Close())
	for _, grant := range []string{
		`GRANT ALL ON ALL TABLES IN SCHEMA public TO "capsa_tpl_limited"`,
		`GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "capsa_tpl_limited"`,
		`GRANT USAGE ON SCHEMA public TO "capsa_tpl_limited"`,
	} {
		_, err = db.ExecContext(t.Context(), grant)
		require.NoError(t, err)
	}
	// What the role was granted names it: the grants go before the role does, or the server keeps the role and the
	// next run on this server refuses to make it again.
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), `DROP OWNED BY "capsa_tpl_limited"`)
		assert.NoError(t, err, "the role's grants in the test database")
		_, err = db.ExecContext(context.Background(), `DROP ROLE "capsa_tpl_limited"`)
		assert.NoError(t, err, "the role")
	})

	own, err := url.Parse(p.URL)
	require.NoError(t, err)
	own.User = url.User(limited)
	asRole := doorConfig(own.String())
	asRole.DatabasePerBase = true
	theirs, _, _, err := asRole.NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = theirs.Close() })
	// The ledger read live as the role: nothing stands in the way of the template's question.
	stands, err := theirs.HasDatabase(t.Context(), store.TemplateDatabase)
	require.NoError(t, err)
	require.False(t, stands)

	logger, buf := templateLog(t)
	asRole.EnsureTemplate(t.Context(), theirs, logger)
	stands, err = theirs.HasDatabase(t.Context(), store.TemplateDatabase)
	require.NoError(t, err)
	assert.False(t, stands, "the template stays missing")
	assert.Contains(t, buf.String(), "may not make a database ("+limited+")")
	assert.Contains(t, buf.String(), store.TemplateStatements)
	assert.Contains(t, buf.String(), "ALTER ROLE "+limited+" CREATEDB, then "+store.TemplateStatements+" — "+store.TemplateOwnership)
	assert.NotContains(t, buf.String(), own.Host, "no address in the line")
	assert.False(t, strings.Contains(buf.String(), p.URL))
}

// cutMaking is the home's store as a making of the template that is cut off meets it: the template is made for real,
// and the context of the making ends there — a server stopped at its start, a making whose caller went away. It
// stands for the moment between one making's CREATE DATABASE and its extensions.
type cutMaking struct {
	store.Store
	cancel context.CancelFunc
}

func (c cutMaking) CreateDatabase(ctx context.Context, name, template string) error {
	if err := c.Store.CreateDatabase(ctx, name, template); err != nil {
		return err
	}
	if name == store.TemplateDatabase {
		c.cancel()
	}
	return nil
}

// A making of the template that is cut off while its extensions are made drops what it made: the drop is a
// cleanup with a time of its own, not the context that was cut. A template made half-way and left standing would
// be refused at every later start, for the extension it lacks, until an administrator dropped it by hand; here a
// later start stands it, at the head of the migrations.
func TestATemplateCutHalfWayIsDroppedAndALaterStartStandsIt(t *testing.T) {
	p := doorDatabase(t)
	drop := func() {
		_, err := p.DB(t).ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
		require.NoError(t, err)
	}
	drop()
	t.Cleanup(drop)

	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	home, _, _, err := on.NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logger, buf := templateLog(t)
	on.EnsureTemplate(ctx, cutMaking{home, cancel}, logger)
	assert.Contains(t, buf.String(), "context canceled", "the line names the cut-off making")
	assert.NotContains(t, buf.String(), "its drop after that", "the drop was not refused with the making")
	assert.False(t, strings.Contains(buf.String(), p.URL), "no address in the line")
	assert.False(t, templateStands(t, home), "the template made half-way is dropped")

	logger, buf = templateLog(t)
	on.EnsureTemplate(t.Context(), home, logger)
	assert.Empty(t, buf.String(), "a later start stands it: nothing of the cut-off making stands in the way")
	dsn, err := postgres.InDatabase(p.URL, store.TemplateDatabase)
	require.NoError(t, err)
	_, state, err := InspectDatabase(t.Context(), dsn)
	require.NoError(t, err)
	assert.Equal(t, versions(t), state.Applied, "at the head of the migrations")
}

// lostRace is the home's store as a process that lost the race for the template meets it: its making of the template
// stands — through the store, with the extensions — and answers then the error of a name another process made
// meanwhile. It stands for the window between one making's CREATE DATABASE and its return.
type lostRace struct {
	store.Store
	dsn string
}

func (l lostRace) CreateDatabase(ctx context.Context, name, template string) error {
	if name != store.TemplateDatabase || template != "template0" {
		return l.Store.CreateDatabase(ctx, name, template)
	}
	if err := l.Store.CreateDatabase(ctx, name, template); err != nil {
		return err
	}
	if err := postgres.CreateExtensions(ctx, l.dsn); err != nil {
		return err
	}
	return l.Store.CreateDatabase(ctx, name, template) // the name stands now
}

// The door NewService gives the service is the making's way to the template: on a home no start has stood the
// template on, a base is made — the template is made from template0 with both extensions, at the head of the
// migrations, and closed before the copy — and with the setting off the door is nil. A process that finds the
// template made meanwhile reads the name again and goes on: alone behind a store that answers the race's error, and
// two doors at once, as two makings on a fresh installation are.
func TestTheDoorStandsTheTemplateForAMaking(t *testing.T) {
	p := doorDatabase(t)
	drop := func() {
		_, err := p.DB(t).ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
		require.NoError(t, err)
	}
	drop()
	t.Cleanup(drop)
	home, _, _, err := doorConfig(p.URL).NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	atTheHead := func(t *testing.T) {
		t.Helper()
		assert.True(t, templateStands(t, home))
		dsn, err := postgres.InDatabase(p.URL, store.TemplateDatabase)
		require.NoError(t, err)
		_, state, err := InspectDatabase(t.Context(), dsn)
		require.NoError(t, err)
		assert.Equal(t, versions(t), state.Applied, "the head of the migrations")
		assert.Empty(t, state.Pending)
		var holding int
		require.NoError(t, p.DB(t).QueryRowContext(t.Context(),
			`SELECT count(*) FROM pg_stat_activity WHERE datname = $1`, store.TemplateDatabase).Scan(&holding))
		assert.Zero(t, holding, "no session holds the template: a copy may be made of it")
	}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("the setting off: no door, nothing asked", func(t *testing.T) {
		off := doorConfig(p.URL)
		assert.Nil(t, off.templateDoor(home))
	})

	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	template, err := postgres.InDatabase(p.URL, store.TemplateDatabase)
	require.NoError(t, err)

	t.Run("a base is made on a home without the template", func(t *testing.T) {
		require.False(t, templateStands(t, home), "no start has stood it")
		svc, err := on.NewService(home, nil, discard)
		require.NoError(t, err)
		b, err := svc.CreateBundle(t.Context(), "agent", "by-the-door", "", "")
		require.NoError(t, err, "the making stands the template and goes on")
		require.NotEmpty(t, b.Database)
		t.Cleanup(func() { _ = home.DropDatabase(context.Background(), b.Database) })
		atTheHead(t)
	})

	t.Run("the template made meanwhile: the name is read again and the door goes on", func(t *testing.T) {
		drop()
		require.NoError(t, on.templateDoor(lostRace{home, template})(t.Context()))
		atTheHead(t)
	})

	t.Run("two doors at once: both go on", func(t *testing.T) {
		drop()
		door := on.templateDoor(home)
		errs := make(chan error, 2)
		for range 2 {
			go func() { errs <- door(t.Context()) }()
		}
		for range 2 {
			require.NoError(t, <-errs)
		}
		atTheHead(t)
	})
}
