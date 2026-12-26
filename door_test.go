package capsa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// doorConfig is a configuration that names one database and nothing else.
func doorConfig(url string) *Config { return &Config{DatabaseURL: url} }

// doorDatabase is a database of the tests' own with the two extensions the schema needs, as an administrator
// made them.
func doorDatabase(t *testing.T) *testdb.PG {
	t.Helper()
	return withDoorExtensions(t, testdb.NewPG(t))
}

// bareDoorDatabase is doorDatabase's made from nothing: no ledger's table and no index in it, as an administrator
// leaves one before any start — for a test that is about what a doctor's run or a restore leaves. The stand's
// template carries the ledger, so a copy of it is not this.
func bareDoorDatabase(t *testing.T) *testdb.PG {
	t.Helper()
	return withDoorExtensions(t, testdb.BarePG(t))
}

func withDoorExtensions(t *testing.T, p *testdb.PG) *testdb.PG {
	t.Helper()
	db := p.DB(t)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
	return p
}

// appliedMigrations is how many rows the ledger holds.
func appliedMigrations(t *testing.T, db *sql.DB) int {
	t.Helper()
	var rows int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM schema_migrations`).Scan(&rows))
	return rows
}

// The door: the database is brought to the schema this binary carries and the store answers on it. A second
// pass changes nothing. The database is made from nothing: a copy of the stand's template may carry the ledger
// already, and would show nothing of what a start applies.
func TestNewStoreBringsTheDatabaseToTheSchemaAndAnswers(t *testing.T) {
	p := bareDoorDatabase(t)
	ctx := t.Context()
	db := p.DB(t)

	st, _, _, err := doorConfig(p.URL).NewStore(ctx)
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	kb, err := st.UpsertBundle(ctx, "kb", "Knowledge", "what we know", "0.3", nil)
	require.NoError(t, err)
	stored, err := st.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, kb.ID, stored.ID)

	migrations, err := postgres.Load(mustSchema(t))
	require.NoError(t, err)
	assert.Len(t, migrations, appliedMigrations(t, db), "every file this binary carries is applied")

	again, _, _, err := doorConfig(p.URL).NewStore(ctx)
	require.NoError(t, err)
	require.NoError(t, again.Close())
	assert.Len(t, migrations, appliedMigrations(t, db), "a second pass applies nothing")
}

func mustSchema(t *testing.T) (f fs.FS) {
	t.Helper()
	f, err := postgres.Schema()
	require.NoError(t, err)
	return f
}

// What a start cannot run with is capsa's own error under the setting's name, reached by its type.
func TestNewStoreNamesWhatAStartCannotRunWith(t *testing.T) {
	t.Run("an extension that is not installed", func(t *testing.T) {
		// A database from nothing: the stand's template stands the extensions in every copy of it.
		p := testdb.BarePG(t)
		_, _, _, err := doorConfig(p.URL).NewStore(t.Context())
		var missing *postgres.ExtensionMissingError
		require.ErrorAs(t, err, &missing)
		assert.Equal(t, postgres.VectorExt, missing.Name)
		assert.Contains(t, err.Error(), "CREATE EXTENSION vector;")
		assert.Contains(t, err.Error(), envDatabaseURL)
	})
	t.Run("a library the server did not load", func(t *testing.T) {
		p := testdb.PlainPG(t)
		_, _, _, err := doorConfig(p.URL).NewStore(t.Context())
		var notLoaded *postgres.LibraryNotLoadedError
		require.ErrorAs(t, err, &notLoaded)
	})
	t.Run("a ledger ahead of the binary", func(t *testing.T) {
		p := doorDatabase(t)
		st, _, _, err := doorConfig(p.URL).NewStore(t.Context())
		require.NoError(t, err)
		require.NoError(t, st.Close())
		_, err = p.DB(t).ExecContext(t.Context(), `INSERT INTO schema_migrations (version, name, checksum) VALUES (9999, 'future', 'x')`)
		require.NoError(t, err)
		_, _, _, err = doorConfig(p.URL).NewStore(t.Context())
		var ahead *postgres.LedgerAheadError
		require.ErrorAs(t, err, &ahead)
		assert.Equal(t, 9999, ahead.Applied)
	})
	t.Run("a string that is not the URL form", func(t *testing.T) {
		_, _, _, err := doorConfig("capsa:5432/capsa").NewStore(t.Context())
		require.ErrorIs(t, err, postgres.ErrNotURL)
		assert.NotContains(t, err.Error(), "5432", "the value is not echoed: one carries a password")
	})
}

// A call cut off is the caller's error, with no word of the server's.
func TestNewStoreCutOffCarriesNoAddress(t *testing.T) {
	p := doorDatabase(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _, err := doorConfig(p.URL).NewStore(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.NotContains(t, err.Error(), p.Name)
}

// vectorIndexDefinition is what the catalogue says of the index of the vector search: "" when none stands.
func vectorIndexDefinition(t *testing.T, db *sql.DB) string {
	t.Helper()
	var def sql.NullString
	err := db.QueryRowContext(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, "chunks_by_vector").Scan(&def)
	if errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	require.NoError(t, err)
	return def.String
}

// atWidth is a configuration that names one database and an embeddings provider whose vectors are dim wide.
func atWidth(dsn string, dim int) *Config {
	return &Config{DatabaseURL: dsn, EmbeddingsBaseURL: "http://127.0.0.1:1/v1", EmbeddingsDim: dim}
}

// The index of the vector search is built at the configured provider's width as at every start, and at another
// width replaces the one that stood — the model was switched. Without a provider nothing is built and the index
// that stands is left.
func TestNewStoreBuildsTheIndexAtTheConfiguredWidth(t *testing.T) {
	p := doorDatabase(t)
	db := p.DB(t)
	open := func(cfg *Config) {
		t.Helper()
		st, _, _, err := cfg.NewStore(t.Context())
		require.NoError(t, err)
		require.NoError(t, st.Close())
	}

	open(atWidth(p.URL, 8))
	assert.Contains(t, vectorIndexDefinition(t, db), "vector(8)")

	open(atWidth(p.URL, 16))
	definition := vectorIndexDefinition(t, db)
	assert.Contains(t, definition, "vector(16)")
	assert.NotContains(t, definition, "vector(8)", "one index stands, at the width in use")

	open(doorConfig(p.URL))
	assert.Equal(t, definition, vectorIndexDefinition(t, db), "no provider: nothing is built and nothing is dropped")
}

// A server that is reached and never speaks: the driver's error names where it dialled — the role, the database,
// the address — and the door's word names the time alone. The listener is this test's own.
func TestNewStoreUnansweredCarriesNoAddress(t *testing.T) {
	heard, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = heard.Close() })
	held := make(chan struct{})
	t.Cleanup(func() { close(held) })
	go func() {
		for {
			conn, err := heard.Accept()
			if err != nil {
				return
			}
			go func() { <-held; _ = conn.Close() }()
		}
	}()
	_, port, err := net.SplitHostPort(heard.Addr().String())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	_, _, _, err = doorConfig("postgres://capsa@127.0.0.1:" + port + "/capsa?sslmode=disable").NewStore(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded, "the time ran out while the connect waited")
	assert.Contains(t, err.Error(), envDatabaseURL, "under the setting's name")
	for _, part := range []string{port, "127.0.0.1", "capsa@"} {
		assert.NotContains(t, err.Error(), part, "no address reaches the word")
	}
	var last error
	for un := err; un != nil; un = errors.Unwrap(un) {
		last = un
	}
	assert.Equal(t, context.DeadlineExceeded, last, "the chain ends at the context's error, not the driver's")
}

// The door's word on a call that ran out of time keeps the class and drops the driver's text.
func TestDoorWordDropsTheDriverAddress(t *testing.T) {
	dialled := fmt.Errorf("failed to connect to `user=capsa database=capsa`: 192.0.2.7:5432 (capsa.example): timeout: %w", context.DeadlineExceeded)
	worded := doorWord(fmt.Errorf("the ledger: %w", dialled))
	assert.Contains(t, worded.Error(), "did not answer in")
	require.ErrorIs(t, worded, context.DeadlineExceeded)
	assert.NotContains(t, worded.Error(), "192.0.2.7")
	assert.NotContains(t, worded.Error(), "capsa.example")
	assert.False(t, errors.Is(worded, dialled), "the driver's error is not in the chain")

	cancelled := doorWord(fmt.Errorf("the ledger: %w", fmt.Errorf("dial: %w", context.Canceled)))
	assert.Equal(t, context.Canceled, cancelled)
}

// The server's refusal in a person's words where a start meets the class; the class is still told apart.
func TestDoorWord(t *testing.T) {
	deadline := context.DeadlineExceeded
	for _, tc := range []struct {
		name, state, want string
		err               error
	}{
		{"not reached", "unknown", "does not answer", nil},
		{"the role refused", "28P01", "refused the role or its password", nil},
		{"no such database", "3D000", "not on this server", nil},
		{"a role that may not create", "42501", "may not make the schema's tables", nil},
		{"the time ran out", "", "did not answer in", deadline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err
			if tc.state != "" {
				err = &postgres.Error{SQLState: tc.state}
			}
			worded := doorWord(fmt.Errorf("the ledger: %w", err))
			assert.Contains(t, worded.Error(), tc.want)
			require.ErrorIs(t, worded, err, "the class is kept for errors.Is")
		})
	}
	// A class a start does not name keeps the store's own word.
	other := doorWord(&postgres.Error{SQLState: "22P02"})
	assert.Contains(t, other.Error(), "22P02")
}

// The setting: one door is named, and a connection string is in the URL form.
func TestLoadConfigReadsTheDatabaseURL(t *testing.T) {
	t.Run("the URL form", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(envDatabaseURL, "postgres://capsa@127.0.0.1:5432/capsa")
		cfg, err := LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, "postgres://capsa@127.0.0.1:5432/capsa", cfg.DatabaseURL)
		assert.NoError(t, cfg.Validate())
	})
	t.Run("a removed setting named", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("CAPSA_HE"+"LIX_URL", "postgres://capsa@127.0.0.1:5432/capsa")
		_, err := LoadConfig("")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_HE"+"LIX_URL was removed")
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL")
		assert.NotContains(t, err.Error(), "postgres://capsa@127.0.0.1:5432/capsa", "the value is not echoed")
	})
	t.Run("a value that is not the URL form", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(envDatabaseURL, "capsa:5432/capsa")
		_, err := LoadConfig("")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL is not a connection string in the URL form")
		assert.NotContains(t, err.Error(), "5432", "the value is not echoed")
	})
	t.Run("a password in the query", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(envDatabaseURL, "postgres://capsa@127.0.0.1:5432/capsa?pass"+"word=one-two-three")
		_, err := LoadConfig("")
		require.ErrorIs(t, err, postgres.ErrPasswordInQuery)
		assert.NotContains(t, err.Error(), "one-two-three", "the value is not echoed")
	})
	t.Run("the TLS key's password in the query", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(envDatabaseURL, "postgres://capsa@127.0.0.1:5432/capsa?sslpass"+"word=one-two-three")
		_, err := LoadConfig("")
		require.ErrorIs(t, err, postgres.ErrPasswordInQuery)
		assert.NotContains(t, err.Error(), "one-two-three", "the value is not echoed")
	})
	t.Run("unset: the door's word", func(t *testing.T) {
		clearEnv(t)
		_, err := LoadConfig("")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL is required")
	})
}
