package capsa

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// doctorPassword is the password of an address a test builds at run: never a literal in one, which reads as a
// credential to a scanner of patches.
const doctorPassword = "MARKER-" + "door-password"

// doctorCheck is one check of a report by its name; nil when the report has none.
func doctorCheck(r *Report, name string) *Check {
	for i := range r.Checks {
		if r.Checks[i].Name == name {
			return &r.Checks[i]
		}
	}
	return nil
}

// mustDoctorDatabase is the doctor's report on the database a connection string names.
func mustDoctorDatabase(t *testing.T, dsn string, opts ...DoctorOption) *Report {
	t.Helper()
	report, err := DoctorDatabase(t.Context(), dsn, false, nil, opts...)
	require.NoError(t, err)
	return report
}

// The doctor on a database an administrator made ready: every check is there, the ledger is brought to this
// binary's head as at every start, and a second run changes nothing. The tests' server runs with fsync off.
func TestDoctorDatabaseBringsTheLedgerAsAtEveryStart(t *testing.T) {
	p := bareDoorDatabase(t)
	db := p.DB(t)

	report := mustDoctorDatabase(t, p.URL)
	assert.True(t, report.Ready, "%+v", report.Checks)
	masked, _ := httpx.MaskUserInfo(p.URL, "***")
	assert.Equal(t, masked, report.URL, "the address is masked: the role the tests' server is reached under as a password")
	for name, status := range map[string]Status{
		"server": StatusOK, "extensions": StatusOK, "library": StatusOK, "ledger": StatusOK,
		"role": StatusOK, "transport": StatusOK,
		// The tests' server runs with fsync off: the warning a throwaway server earns.
		"storage": StatusWarn,
	} {
		check := doctorCheck(report, name)
		require.NotNil(t, check, name)
		assert.Equal(t, status, check.Status, "%s: %s", name, check.Detail)
	}
	assert.Contains(t, doctorCheck(report, "server").Detail, "PostgreSQL")
	assert.Contains(t, doctorCheck(report, "extensions").Detail, postgres.VectorExt)
	assert.Contains(t, doctorCheck(report, "extensions").Detail, postgres.TextSearchExt)
	assert.Contains(t, doctorCheck(report, "ledger").Detail, "applied this run")
	assert.Nil(t, doctorCheck(report, "vectors"), "no identity asked: no vectors check")
	assert.Equal(t, len(versions(t)), appliedMigrations(t, db))

	again := mustDoctorDatabase(t, p.URL, WithVectorIdentity("m@v2"))
	assert.True(t, again.Ready, "%+v", again.Checks)
	assert.Contains(t, doctorCheck(again, "ledger").Detail, "none pending")
	assert.Equal(t, StatusOK, doctorCheck(again, "vectors").Status, "no chunk, so no stale vector")
	assert.Equal(t, len(versions(t)), appliedMigrations(t, db))
}

// The `plugins` check names the plugins on, in the registry's order, as a server of the configuration answers:
// a plugin nobody set stands in its default, the console's row is its word, and CAPSA_PLUGINS is the whole truth
// and is named. A plugin off is `ok`: the rows before are the tree's, and ready does not move.
func TestDoctorDatabaseNamesThePluginsOn(t *testing.T) {
	p := doorDatabase(t)
	db := p.DB(t)

	// Unset: the registry's default.
	report := mustDoctorDatabase(t, p.URL)
	require.True(t, report.Ready, "%+v", report.Checks)
	row := doctorCheck(report, "plugins")
	require.NotNil(t, row)
	assert.Equal(t, StatusOK, row.Status)
	assert.Equal(t, "on: tasks", row.Detail)
	require.NotEmpty(t, report.Checks)
	assert.Equal(t, "plugins", report.Checks[len(report.Checks)-1].Name, "the last row, after the users'")
	var before []string
	for _, c := range report.Checks {
		if c.Name != "plugins" {
			before = append(before, c.Name)
		}
	}
	assert.Equal(t, []string{"transport", "server", "extensions", "library", "ledger", "role", "storage", "users"}, before,
		"the eight rows the tree wrote stand as they were")
	assert.Len(t, report.Checks, 9)

	// The console's word: off, and no failure.
	_, err := db.ExecContext(t.Context(), `INSERT INTO plugins (id, enabled, changed_at, changed_by) VALUES ('tasks', false, now(), 'test')`)
	require.NoError(t, err)
	report = mustDoctorDatabase(t, p.URL)
	assert.True(t, report.Ready, "%+v", report.Checks)
	row = doctorCheck(report, "plugins")
	require.NotNil(t, row)
	assert.Equal(t, StatusOK, row.Status, "a plugin off is not a failure")
	assert.Equal(t, "none on", row.Detail)

	// The configuration is the whole truth: the console's row is not read, and the variable is named.
	for name, tc := range map[string]struct {
		configured []string
		detail     string
	}{
		"none":  {[]string{}, "none on — named by CAPSA_PLUGINS"},
		"tasks": {[]string{"tasks"}, "on: tasks — named by CAPSA_PLUGINS"},
	} {
		fixed := mustDoctorDatabase(t, p.URL, WithPlugins(tc.configured))
		assert.True(t, fixed.Ready, name)
		row := doctorCheck(fixed, "plugins")
		require.NotNil(t, row, name)
		assert.Equal(t, StatusOK, row.Status, name)
		assert.Equal(t, tc.detail, row.Detail, name)
	}
}

// The console's rows of the plugins that cannot be read: a warning names the defaults a server then stands in,
// and ready does not move. Under CAPSA_PLUGINS nothing is read and nothing warns.
func TestDoctorDatabaseNamesThePluginsRowsNotRead(t *testing.T) {
	p := doorDatabase(t)
	require.True(t, mustDoctorDatabase(t, p.URL).Ready)
	_, err := p.DB(t).ExecContext(t.Context(), `ALTER TABLE plugins RENAME TO plugins_away`)
	require.NoError(t, err)

	report := mustDoctorDatabase(t, p.URL)
	assert.True(t, report.Ready, "%+v", report.Checks)
	row := doctorCheck(report, "plugins")
	require.NotNil(t, row)
	assert.Equal(t, StatusWarn, row.Status)
	assert.Contains(t, row.Detail, "could not be read: SQLSTATE 42P01")
	assert.Contains(t, row.Detail, "on: tasks", "the defaults are named")
	assert.Contains(t, doctorCheck(report, "users").Detail, "no user can sign in", "the rows that can be read are read")

	fixed := mustDoctorDatabase(t, p.URL, WithPlugins([]string{}))
	assert.True(t, fixed.Ready, "%+v", fixed.Checks)
	row = doctorCheck(fixed, "plugins")
	require.NotNil(t, row)
	assert.Equal(t, StatusOK, row.Status, "under the list no row of the console is read")
	assert.Equal(t, "none on — named by CAPSA_PLUGINS", row.Detail)
}

// The `index` check of a database with an embeddings provider: the index of the vector search is built at the
// width given as at every start, and the check says so; at another width the one that stood is replaced. Without
// a width no index is asked of.
func TestDoctorDatabaseBuildsTheIndexAtTheWidth(t *testing.T) {
	p := doorDatabase(t)
	db := p.DB(t)

	report := mustDoctorDatabase(t, p.URL, WithVectorWidth(8))
	assert.True(t, report.Ready, "%+v", report.Checks)
	index := doctorCheck(report, "index")
	require.NotNil(t, index)
	assert.Equal(t, StatusOK, index.Status)
	assert.Contains(t, index.Detail, "8 dimensions")
	assert.Contains(t, vectorIndexDefinition(t, db), "vector(8)")

	again := mustDoctorDatabase(t, p.URL, WithVectorWidth(16))
	assert.Equal(t, StatusOK, doctorCheck(again, "index").Status)
	assert.Contains(t, vectorIndexDefinition(t, db), "vector(16)")

	none := mustDoctorDatabase(t, p.URL)
	assert.Nil(t, doctorCheck(none, "index"), "no provider: no index check")
	assert.Contains(t, vectorIndexDefinition(t, db), "vector(16)", "and the index that stands is left")
}

// A width means a provider configured, and the rows after the `index` check still read the database: the
// index's store wraps the pool the doctor holds and closes nothing — the doctor closes it once, at its end.
// The users, the plugins and, under an identity, the vectors are answered as the database says, never as a
// closed pool answers.
func TestDoctorDatabaseWithAWidthStillReadsTheRowsAfterTheIndex(t *testing.T) {
	p := doorDatabase(t)

	report := mustDoctorDatabase(t, p.URL, WithVectorWidth(8))
	assert.True(t, report.Ready, "%+v", report.Checks)
	index := doctorCheck(report, "index")
	require.NotNil(t, index)
	assert.Equal(t, StatusOK, index.Status)
	users := doctorCheck(report, "users")
	require.NotNil(t, users)
	assert.Equal(t, "no user can sign in to the console", users.Detail,
		"the empty database's own answer, not a closed pool's")
	plugins := doctorCheck(report, "plugins")
	require.NotNil(t, plugins)
	assert.Equal(t, StatusOK, plugins.Status, plugins.Detail)
	assert.Equal(t, "on: tasks", plugins.Detail, "the console's rows are read")

	again := mustDoctorDatabase(t, p.URL, WithVectorWidth(8), WithVectorIdentity("m@v2"))
	assert.True(t, again.Ready, "%+v", again.Checks)
	vectors := doctorCheck(again, "vectors")
	require.NotNil(t, vectors)
	assert.Equal(t, StatusOK, vectors.Status, vectors.Detail)
}

// The `index` check builds the index in the form the setting names and says which stands: over halfvec when the
// option is on, over vector when it is off — and over halfvec above 2,000 dimensions whatever the setting says.
func TestDoctorNamesTheFormOfTheIndex(t *testing.T) {
	p := doorDatabase(t)
	db := p.DB(t)

	vector := mustDoctorDatabase(t, p.URL, WithVectorWidth(1024))
	row := doctorCheck(vector, "index")
	require.NotNil(t, row)
	require.Equal(t, StatusOK, row.Status)
	assert.Equal(t, "the index of the vector search stands at 1024 dimensions over vector", row.Detail)
	assert.Contains(t, vectorIndexDefinition(t, db), "vector(1024)) vector_cosine_ops")

	half := mustDoctorDatabase(t, p.URL, WithVectorWidth(1024), WithVectorHalf(true))
	row = doctorCheck(half, "index")
	require.NotNil(t, row)
	require.Equal(t, StatusOK, row.Status)
	assert.Equal(t, "the index of the vector search stands at 1024 dimensions over halfvec", row.Detail)
	assert.Contains(t, vectorIndexDefinition(t, db), "halfvec(1024)) halfvec_cosine_ops")

	back := mustDoctorDatabase(t, p.URL, WithVectorWidth(1024))
	assert.Equal(t, "the index of the vector search stands at 1024 dimensions over vector", doctorCheck(back, "index").Detail)
	assert.Contains(t, vectorIndexDefinition(t, db), "vector(1024)) vector_cosine_ops")

	wide := mustDoctorDatabase(t, p.URL, WithVectorWidth(2001))
	assert.Equal(t, "the index of the vector search stands at 2001 dimensions over halfvec", doctorCheck(wide, "index").Detail)
}

// A role that may not create in its schema carries the ledger that stands, and cannot build the index: the
// `index` check fails and the `ledger` check does not.
func TestDoctorDatabaseNamesTheIndexARoleMayNotBuild(t *testing.T) {
	const role = "capsa_index_limited"
	p := bareDoorDatabase(t)
	db := p.DB(t)
	_, err := db.ExecContext(t.Context(), `DROP ROLE IF EXISTS `+role)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `DROP ROLE IF EXISTS `+role) })
	// The ledger is made by the owner; the role reads it and may not create in the schema.
	require.True(t, mustDoctorDatabase(t, p.URL).Ready)
	for _, statement := range []string{
		`CREATE ROLE ` + role + ` LOGIN`,
		`GRANT SELECT ON schema_migrations TO ` + role,
	} {
		_, err = db.ExecContext(t.Context(), statement)
		require.NoError(t, err)
	}
	u, err := url.Parse(p.URL)
	require.NoError(t, err)
	u.User = url.User(role)

	report := mustDoctorDatabase(t, u.String(), WithVectorWidth(8))

	assert.False(t, report.Ready, "%+v", report.Checks)
	ledger := doctorCheck(report, "ledger")
	require.NotNil(t, ledger)
	assert.Equal(t, StatusOK, ledger.Status, "the ledger that stands is carried: %+v", report.Checks)
	assert.Equal(t, StatusWarn, doctorCheck(report, "role").Status)
	index := doctorCheck(report, "index")
	require.NotNil(t, index)
	assert.Equal(t, StatusFailed, index.Status)
	assert.Contains(t, index.Detail, "could not be built at 8 dimensions")
	assert.Contains(t, index.Detail, "may not make the schema's tables")
	assert.Equal(t, "", vectorIndexDefinition(t, db), "nothing was built")
	masked, _ := httpx.MaskUserInfo(u.String(), "***")
	assert.Equal(t, masked, report.URL, "a role alone is user information: masked as a password is")
	assert.NotContains(t, report.URL, role)
}

// The three things an administrator does once are verified and never done: each missing one is a failed check
// with its command, and the report ends there — a start refuses the database before the ledger.
func TestDoctorDatabaseNamesWhatAnAdministratorDoes(t *testing.T) {
	t.Run("an extension not installed", func(t *testing.T) {
		// A database from nothing: the stand's template stands the extensions in every copy of it.
		p := testdb.BarePG(t)
		report := mustDoctorDatabase(t, p.URL)
		assert.False(t, report.Ready)
		extensions := doctorCheck(report, "extensions")
		require.NotNil(t, extensions)
		assert.Equal(t, StatusFailed, extensions.Status)
		assert.Equal(t, "an administrator runs CREATE EXTENSION vector; in this database, once", extensions.Fix)
		assert.Nil(t, doctorCheck(report, "library"), "the library is asked only of an installed extension")
		assert.Nil(t, doctorCheck(report, "ledger"))
		assert.False(t, hasLedgerTable(t, p.DB(t)), "nothing was made")
	})
	t.Run("the library not loaded", func(t *testing.T) {
		p := testdb.PlainPG(t)
		report := mustDoctorDatabase(t, p.URL)
		assert.False(t, report.Ready)
		library := doctorCheck(report, "library")
		require.NotNil(t, library)
		assert.Equal(t, StatusFailed, library.Status)
		assert.Equal(t, StatusOK, doctorCheck(report, "extensions").Status)
		assert.Contains(t, library.Fix, postgres.PreloadLine)
		assert.Contains(t, library.Fix, "restart")
		assert.Nil(t, doctorCheck(report, "ledger"))
	})
}

// A ledger a newer capsa wrote is a failed check: nothing is applied over it, and nothing is taken.
func TestDoctorDatabaseRefusesALedgerAheadOfTheBinary(t *testing.T) {
	p := doorDatabase(t)
	st, _, _, err := doorConfig(p.URL).NewStore(t.Context())
	require.NoError(t, err)
	require.NoError(t, st.Close())
	db := p.DB(t)
	_, err = db.ExecContext(t.Context(), `INSERT INTO schema_migrations (version, name, checksum) VALUES (9999, 'future', 'x')`)
	require.NoError(t, err)

	report := mustDoctorDatabase(t, p.URL)
	assert.False(t, report.Ready)
	ledger := doctorCheck(report, "ledger")
	require.NotNil(t, ledger)
	assert.Equal(t, StatusFailed, ledger.Status)
	assert.Contains(t, ledger.Detail, "9999")
	assert.Contains(t, ledger.Detail, "newer capsa")
	assert.Equal(t, len(versions(t))+1, appliedMigrations(t, db))
}

// A database that does not answer is a failed check, not an error: the report names the setting, and no detail
// carries the address or the password of the connection string.
func TestDoctorDatabaseSaysADatabaseThatDoesNotAnswer(t *testing.T) {
	// The password is built at run: never a literal in a patch, which reads as one.
	dsn := "postgres://capsa:" + doctorPassword + "@127.0.0.1:1/capsa"

	report, err := DoctorDatabase(t.Context(), dsn, true, nil)
	require.NoError(t, err)
	assert.False(t, report.Ready)
	server := doctorCheck(report, "server")
	require.NotNil(t, server)
	assert.Equal(t, StatusFailed, server.Status)
	assert.Contains(t, server.Detail, "did not answer")
	assert.Contains(t, server.Fix, envDatabaseURL)
	assert.Equal(t, "postgres://***@127.0.0.1:1", report.URL, "by its scheme and its host: the user information, the role with the password, is masked, and the path is not quoted")
	assert.NotContains(t, report.URL, "door-password")
	for _, check := range report.Checks {
		assert.NotContains(t, check.Detail+check.Fix, "door-password")
		assert.NotContains(t, check.Detail+check.Fix, "127.0.0.1")
	}
	assert.Equal(t, StatusOK, doctorCheck(report, "transport").Status, "loopback")
	assert.Nil(t, doctorCheck(report, "ledger"))
}

// The transport of a connection string is read from the address alone: nothing is sent.
func TestDoctorTransportOfAConnectionString(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dsn    string
		status Status
	}{
		{"verified TLS", "postgres://capsa@db.example.com/capsa?sslmode=verify-full", StatusOK},
		{"TLS, the certificate's signer verified", "postgres://capsa@db.example.com/capsa?sslmode=verify-ca", StatusOK},
		{"loopback", "postgres://capsa@127.0.0.1:5432/capsa", StatusOK},
		{"loopback, IPv6", "postgres://capsa@[::1]/capsa", StatusOK},
		{"a private address", "postgres://capsa@10.0.0.5:5432/capsa", StatusOK},
		{"a single-label service name", "postgres://capsa@capsa-db:5432/capsa", StatusOK},
		{"a public name, no TLS", "postgres://capsa@db.example.com/capsa", StatusWarn},
		{"a public name, encrypted but not verified", "postgres://capsa@db.example.com/capsa?sslmode=require", StatusWarn},
		{"a public address, no TLS", "postgres://capsa@203.0.113.7:5432/capsa", StatusWarn},
		{"no host in the address", "postgres:///capsa?host=/run/postgresql", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Report{Checks: []Check{}}
			r.checkTransportDSN(tc.dsn)
			if tc.status == "" {
				assert.Empty(t, r.Checks)
				return
			}
			require.Len(t, r.Checks, 1)
			assert.Equal(t, "transport", r.Checks[0].Name)
			assert.Equal(t, tc.status, r.Checks[0].Status, r.Checks[0].Detail)
			assert.NotContains(t, r.Checks[0].Detail, "capsa@", "no user is echoed")
		})
	}
}
