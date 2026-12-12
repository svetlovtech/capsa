package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// With CAPSA_DATABASE_PER_BASE on, the CLI's import makes a base in a database of its own and its export gives the
// bytes the home gives. capsa serve alone stands the template: with none standing the import is refused with the
// three statements an administrator runs, and nothing is written.
func TestWithTheSettingOnTheCLIMakesABaseInItsOwnDatabase(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	drop := func() {
		_, err := db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
		require.NoError(t, err)
	}
	drop()
	t.Cleanup(drop)
	t.Setenv(envDatabaseURL, dsn)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)

	// The home's export of the fixture, with the setting off: what a base's own export is held to.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "inthehome")
	require.NoError(t, err)
	inTheHome := filepath.Join(t.TempDir(), "home")
	_, err = cliRun(t, "export", flagDir, inTheHome, flagSlug, "inthehome")
	require.NoError(t, err)

	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")

	// No template stands: refused with the statements, and nothing is written.
	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "own")
	require.Error(t, err)
	assert.ErrorContains(t, err, store.TemplateStatements)
	_, err = home.GetBundle(t.Context(), "own")
	assert.ErrorIs(t, err, store.ErrNotFound, "no row names a base that was not made")

	// A start stands the template: here the configuration's own.
	(&capsa.Config{DatabaseURL: dsn, DatabasePerBase: true}).EnsureTemplate(t.Context(), home, slog.New(slog.NewTextHandler(io.Discard, nil)))

	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "own")
	require.NoError(t, err)

	b, err := home.GetBundle(t.Context(), "own")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database, "the registry names the base's database")
	stands, err := home.HasDatabase(t.Context(), b.Database)
	require.NoError(t, err)
	assert.True(t, stands)
	contents, err := home.ListConceptContents(t.Context(), "own")
	require.NoError(t, err)
	assert.Empty(t, contents, "the home holds none of the base's concepts")

	own := filepath.Join(t.TempDir(), "own")
	_, err = cliRun(t, "export", flagDir, own, flagSlug, "own")
	require.NoError(t, err)
	assert.Equal(t, treeFiles(t, inTheHome), treeFiles(t, own), "the export is the home's, file for file and byte for byte")
}
