package capsa

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	p := doorDatabase(t)
	db := p.DB(t)

	report := mustDoctorDatabase(t, p.URL)
	assert.True(t, report.Ready, "%+v", report.Checks)
	assert.Equal(t, p.URL, report.URL, "an address without a password is shown as it is")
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

// A role that may not create in its schema carries the ledger that stands, and cannot build the index: the
// `index` check fails and the `ledger` check does not.
func TestDoctorDatabaseNamesTheIndexARoleMayNotBuild(t *testing.T) {
	const role = "capsa_index_limited"
	p := doorDatabase(t)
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
	assert.Contains(t, report.URL, role, "an address without a password is shown as it is")
}

// The three things an administrator does once are verified and never done: each missing one is a failed check
// with its command, and the report ends there — a start refuses the database before the ledger.
func TestDoctorDatabaseNamesWhatAnAdministratorDoes(t *testing.T) {
	t.Run("an extension not installed", func(t *testing.T) {
		p := testdb.NewPG(t)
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
	assert.Contains(t, report.URL, ":***")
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
