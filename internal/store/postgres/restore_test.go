package postgres

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A restore that fails at the third database of the archive leaves the second restored. The home and the first
// base's database — which the run made, the server lacking it — are restored; the second base's database stands from
// before the run, as an administrator made it, and it is the administrator's: the role that restores may not make a
// table in it, and that is the failure. What the run made and restored is not taken back — taking it back left the
// home's registry naming a database the server no longer had —, and the error names every database by its state.
func TestARestoreThatFailsAtTheThirdDatabaseLeavesTheSecond(t *testing.T) {
	path, m, names := archiveWithBases(t)
	livePG := emptyWithExtensions(t)
	live := home(livePG)
	db := livePG.DB(t)
	const role = "pgdb_restore_late"
	_, err := db.ExecContext(t.Context(), `CREATE ROLE "`+role+`" LOGIN NOSUPERUSER CREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	// The role is dropped after what it owns — the first base's database and the template — and its grants in the home.
	t.Cleanup(func() {
		ctx := context.Background()
		for _, name := range []string{names[0], store.TemplateDatabase} {
			_, _ = db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		}
		dropRole(t, db, role)
	})
	own := asRole(t, live.URL, role)
	// What a role capsa serves as needs in a home it does not own.
	var homeName string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT current_database()`).Scan(&homeName))
	for _, grant := range []string{
		`GRANT USAGE ON SCHEMA public TO "` + role + `"`,
		`GRANT CREATE ON SCHEMA public TO "` + role + `"`,
		`GRANT CREATE ON DATABASE "` + homeName + `" TO "` + role + `"`,
	} {
		_, err = db.ExecContext(t.Context(), grant)
		require.NoError(t, err)
	}
	handed(t, livePG, own, store.TemplateDatabase)
	// The second base's database stands from before the run: empty, with the two extensions, the administrator's.
	emptyAround(t, live, names[1])

	_, err = restoreOfOpt(t, path, RestoreOptions{PerBase: true, Width: uint(about.Width)}, Source{Name: HomeName, URL: own})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "SQLSTATE 42501", "the second base's database refused the role's table")
	assert.Contains(t, err.Error(), "restored and standing: home, "+names[0])
	assert.Contains(t, err.Error(), "not restored: "+names[1])

	// Every database by its state, as the superuser reads them: the two restored hold every table where the archive
	// had it, with the restore's one audit row; the third is as it stood.
	states := []struct {
		name     string
		i        int
		restored bool
	}{
		{"the home", 0, true},
		{"the first base's database, made by the run", 1, true},
		{"the second base's database, which refused a table", 2, false},
	}
	for _, st := range states {
		t.Run(st.name, func(t *testing.T) {
			d := &m.Databases[st.i]
			url := live.URL
			if d.Base {
				stands, err := hasDatabase(t.Context(), db, d.Name)
				require.NoError(t, err)
				require.True(t, stands, "%s stands", d.Name)
				url = mustInDatabase(t, live.URL, d.Name)
			}
			pool, err := Open(url)
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
			if !st.restored {
				assert.False(t, hasTable(t, pool, ledgerTable), "as it stood before the run: no table of the schema")
				return
			}
			want := make(map[string]int64, len(d.Tables))
			for _, tb := range d.Tables {
				want[tb.Name] = tb.Rows
			}
			got := countsOf(t, pool, d)
			delete(want, "audit_log")
			delete(got, "audit_log")
			assert.Equal(t, want, got, "every table where the archive had it")
			var rows int64
			require.NoError(t, pool.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log WHERE action = 'backup.restore'`).Scan(&rows))
			assert.Equal(t, int64(1), rows, "one audit row of the restore")
		})
	}
}
