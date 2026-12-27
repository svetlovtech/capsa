package main

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// storeOnDatabase opens the store of a database of its own — a base's — beside the home's: what the service opens for
// a base the registry names a database for. It is closed when the test ends.
func storeOnDatabase(t *testing.T, dsn, database string) store.Store {
	t.Helper()
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + database
	db, err := sql.Open("pgx", u.String())
	require.NoError(t, err)
	s, err := postgres.New(t.Context(), db)
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, s.Close())
		assert.NoError(t, db.Close())
	})
	return s
}

// The export of a base carries no concept of the trash, and a base with nothing in its trash exports byte for byte
// as it did before another concept was deleted. The trash is the import's prune's, in the home and in a base of a
// database of its own alike; the restore — the store's, the one write the route makes — brings the file back as it
// was, and so does the import of its file. A clean base is exported again after the delete of another base's
// concept: the same bytes, file for file.
// The manifest is written from the live concepts: it lists none of the trash, and lists the file again once restored.
func TestTheExportCarriesNoConceptOfTheTrash(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	dropTemplate(t, db)
	t.Cleanup(func() { dropTemplate(t, db) })
	t.Setenv(envDatabaseURL, dsn)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	// The bundle with one file fewer: what a prune takes is the one the directory no longer holds.
	fewer := copyBundle(t, smoke)
	entries, err := os.ReadDir(filepath.Join(fewer, "concepts"))
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	gone := filepath.ToSlash(filepath.Join("concepts", strings.TrimSuffix(entries[0].Name(), ".md")))
	require.NoError(t, os.Remove(filepath.Join(fewer, "concepts", entries[0].Name())))

	for _, tc := range []struct{ setting, clean, pruned string }{
		{"off", "cleanhome", "prunedhome"},
		{"on", "cleanown", "prunedown"},
	} {
		t.Run("databases per base "+tc.setting, func(t *testing.T) {
			t.Setenv("CAPSA_DATABASE_PER_BASE", tc.setting)
			export := func(slug string) map[string]string {
				t.Helper()
				dir := filepath.Join(t.TempDir(), slug)
				_, err := cliRun(t, "export", flagDir, dir, flagSlug, slug)
				require.NoError(t, err)
				return treeFiles(t, dir)
			}
			storeOf := func(slug string) store.Store {
				t.Helper()
				b, err := home.GetBundle(t.Context(), slug)
				require.NoError(t, err)
				if b.Database == "" {
					return home
				}
				return storeOnDatabase(t, dsn, b.Database)
			}

			// A base in a database of its own leaves it behind on an adopted server: it is dropped when the test ends.
			dropBase := func(slug string) {
				t.Helper()
				made, err := home.GetBundle(t.Context(), slug)
				require.NoError(t, err)
				if made.Database != "" {
					teststore.DropDatabases(t, db, made.Database)
				}
			}

			_, err = cliRun(t, "import", flagDir, smoke, flagSlug, tc.clean)
			require.NoError(t, err)
			dropBase(tc.clean)
			cleanBefore := export(tc.clean)

			// Another base loses a concept: the prune is the trash's door.
			_, err = cliRun(t, "import", flagDir, smoke, flagSlug, tc.pruned)
			require.NoError(t, err)
			dropBase(tc.pruned)
			_, err = cliRun(t, "import", flagDir, fewer, flagSlug, tc.pruned, "--prune", "--yes")
			require.NoError(t, err)

			assert.Equal(t, cleanBefore, export(tc.clean), "a base with nothing in its trash exports as it did before the delete")
			inTrash := export(tc.pruned)
			assert.NotContains(t, inTrash, gone+".md", "the export carries no concept of the trash")
			expected, live := map[string]string{}, map[string]string{}
			for name, body := range cleanBefore {
				if name != gone+".md" && name != "index.md" {
					expected[name] = body
				}
			}
			for name, body := range inTrash {
				if name != "index.md" {
					live[name] = body
				}
			}
			assert.Equal(t, expected, live, "and every other concept as the clean base has it")
			assert.NotContains(t, inTrash["index.md"], gone+".md", "the manifest lists none of the trash")

			// The restore brings the file back: the base exports what a clean one does, file for file.
			b, err := home.GetBundle(t.Context(), tc.pruned)
			require.NoError(t, err)
			_, err = storeOf(tc.pruned).RestoreConcept(t.Context(), b.ID, gone, store.AuditRow{Action: store.ActionConceptRestore})
			require.NoError(t, err)
			assert.Equal(t, cleanBefore, export(tc.pruned), "the file is back as it was")

			// A file whose concept is in the trash is put there again by the prune; the same file, back in the
			// directory, leaves it there — a delete is not undone in silence.
			_, err = cliRun(t, "import", flagDir, fewer, flagSlug, tc.pruned, "--prune", "--yes")
			require.NoError(t, err)
			assert.NotContains(t, export(tc.pruned), gone+".md", "in the trash again")
			_, err = cliRun(t, "import", flagDir, smoke, flagSlug, tc.pruned)
			require.NoError(t, err)
			assert.NotContains(t, export(tc.pruned), gone+".md", "an unchanged file leaves the trash alone")

			// A file that changed brings the concept back: live, and the base exports it with the others.
			changed := copyBundle(t, smoke)
			file := filepath.Join(changed, gone+".md")
			body, err := os.ReadFile(file)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file, append(body, "\nA line changed on purpose.\n"...), 0o600))
			_, err = cliRun(t, "import", flagDir, changed, flagSlug, tc.pruned)
			require.NoError(t, err)
			back := export(tc.pruned)
			assert.Contains(t, back, gone+".md", "a changed file makes the path live")
			assert.Equal(t, string(body)+"\nA line changed on purpose.\n", back[gone+".md"])
			assert.Contains(t, back["index.md"], gone+".md", "and the manifest lists it again")
		})
	}
}
