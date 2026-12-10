package capsa

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"testing"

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
	p := testdb.NewPG(t)
	db := p.DB(t)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension); err != nil {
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
// pass changes nothing.
func TestNewStoreBringsTheDatabaseToTheSchemaAndAnswers(t *testing.T) {
	p := doorDatabase(t)
	ctx := t.Context()
	db := p.DB(t)

	st, err := doorConfig(p.URL).NewStore(ctx)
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

	again, err := doorConfig(p.URL).NewStore(ctx)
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
		p := testdb.NewPG(t)
		_, err := doorConfig(p.URL).NewStore(t.Context())
		var missing *postgres.ExtensionMissingError
		require.ErrorAs(t, err, &missing)
		assert.Equal(t, postgres.VectorExt, missing.Name)
		assert.Contains(t, err.Error(), "CREATE EXTENSION vector;")
		assert.Contains(t, err.Error(), envDatabaseURL)
	})
	t.Run("a library the server did not load", func(t *testing.T) {
		p := testdb.PlainPG(t)
		_, err := doorConfig(p.URL).NewStore(t.Context())
		var notLoaded *postgres.LibraryNotLoadedError
		require.ErrorAs(t, err, &notLoaded)
	})
	t.Run("a ledger ahead of the binary", func(t *testing.T) {
		p := doorDatabase(t)
		st, err := doorConfig(p.URL).NewStore(t.Context())
		require.NoError(t, err)
		require.NoError(t, st.Close())
		_, err = p.DB(t).ExecContext(t.Context(), `INSERT INTO schema_migrations (version, name, checksum) VALUES (9999, 'future', 'x')`)
		require.NoError(t, err)
		_, err = doorConfig(p.URL).NewStore(t.Context())
		var ahead *postgres.LedgerAheadError
		require.ErrorAs(t, err, &ahead)
		assert.Equal(t, 9999, ahead.Applied)
	})
	t.Run("a string that is not the URL form", func(t *testing.T) {
		_, err := doorConfig("capsa:5432/capsa").NewStore(t.Context())
		require.ErrorIs(t, err, postgres.ErrNotURL)
		assert.NotContains(t, err.Error(), "5432", "the value is not echoed: one carries a password")
	})
}

// A call cut off is the caller's error, with no word of the server's.
func TestNewStoreCutOffCarriesNoAddress(t *testing.T) {
	p := doorDatabase(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := doorConfig(p.URL).NewStore(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.NotContains(t, err.Error(), p.Name)
}

// The server's refusal in a person's words where a start meets the class; the class is still told apart.
func TestDoorWord(t *testing.T) {
	deadline := fmt.Errorf("the ledger: %w", context.DeadlineExceeded)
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
	t.Run("both doors named", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(envDatabaseURL, "postgres://capsa@127.0.0.1:5432/capsa")
		t.Setenv("CAPSA_HELIX_URL", urlLocalHelix)
		_, err := LoadConfig("")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL and CAPSA_HELIX_URL are both set")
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
	t.Run("unset: the other door's word", func(t *testing.T) {
		clearEnv(t)
		_, err := LoadConfig("")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_HELIX_URL is required")
	})
}
