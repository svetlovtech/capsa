package database

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// checkOf returns the report's check of that name.
func checkOf(t *testing.T, r Report, name string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %q check in %v", name, checkNames(r))
	return Check{}
}

// checkNames lists the names of the report's checks, in order.
func checkNames(r Report) []string {
	names := make([]string, 0, len(r.Checks))
	for _, c := range r.Checks {
		names = append(names, c.Name)
	}
	return names
}

// assertAllOK fails unless every check of the report is ok and needs no fix.
func assertAllOK(t *testing.T, r Report) {
	t.Helper()
	assert.True(t, r.Ready, "ready: %+v", r.Checks)
	for _, c := range r.Checks {
		assert.Equal(t, StatusOK, c.Status, "%s: %+v", c.Name, c)
		assert.Empty(t, c.Fix, "%s: an ok check needs no fix", c.Name)
	}
}

// assertNoPassword fails when the report carries the credentials of u the way
// the url spells them: the doctor masks the password and must never echo it.
func assertNoPassword(t *testing.T, r Report, u *url.URL) {
	t.Helper()
	password, set := u.User.Password()
	if !set || password == "" {
		t.Log("the url has no password to leak")
		return
	}
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), url.UserPassword(u.User.Username(), password).String(), "the report never echoes the password")
}

// assertMasked fails unless the connect check shows the url of u with its
// password replaced by the mask. The detail is the url, then ": " and the
// server's answer; the mask itself is compared once decoded, so that the
// assertion holds however the url package escapes the asterisks.
func assertMasked(t *testing.T, c Check, u *url.URL) {
	t.Helper()
	shown, err := url.Parse(strings.SplitN(c.Detail, ": ", 2)[0])
	require.NoError(t, err, c.Detail)
	assert.Equal(t, u.User.Username(), shown.User.Username())
	password, set := shown.User.Password()
	assert.True(t, set, "the password is masked: %s", c.Detail)
	assert.Equal(t, "***", password, "the password is masked")
	assert.Equal(t, u.Host, shown.Host)
	assert.Equal(t, u.Path, shown.Path)
}

// rolePassword is the password of the role TestDoctorRoleWithoutCreate makes:
// long enough that its absence from a report means something.
const rolePassword = "nocreate-password-not-shown"

// A fresh database has neither pgvector nor pg_search in it. The doctor
// names the fix for each, --fix makes them, and the database is ready from
// then on with no fixing.
func TestDoctorFreshDatabaseFixCreatesExtension(t *testing.T) {
	ctx := t.Context()
	dsn := scratch(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	before, err := Doctor(ctx, dsn, false, nil, "m", nil)
	require.NoError(t, err)
	assert.False(t, before.Ready)
	assert.Equal(t, []string{"connect", "postgresql", "pgvector", "pg_search", "role"}, checkNames(before),
		"the schema is not examined while an earlier check fails")
	pgvector := checkOf(t, before, "pgvector")
	assert.Equal(t, StatusFailed, pgvector.Status)
	assert.Contains(t, pgvector.Detail, "not created")
	assert.Contains(t, pgvector.Fix, "doctor --fix")
	pgsearch := checkOf(t, before, "pg_search")
	assert.Equal(t, StatusFailed, pgsearch.Status)
	assert.Contains(t, pgsearch.Detail, "on the server but not created in this database")
	assert.Contains(t, pgsearch.Fix, "CREATE EXTENSION pg_search CASCADE")
	assert.Contains(t, pgsearch.Fix, searchRequirement)

	fixed, err := Doctor(ctx, dsn, true, logger, "m", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"connect", "postgresql", "pgvector", "pg_search", "role", "schema"}, checkNames(fixed))
	assertAllOK(t, fixed)
	assert.Contains(t, checkOf(t, fixed, "pgvector").Detail, "created in this database")
	assert.Contains(t, checkOf(t, fixed, "pg_search").Detail, "created in this database")
	assert.Contains(t, logs.String(), "doctor created the pgvector extension")
	assert.Contains(t, logs.String(), "doctor created the pg_search extension")
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	assertMasked(t, checkOf(t, fixed, "connect"), u)
	assertNoPassword(t, fixed, u)

	after, err := Doctor(ctx, dsn, false, logger, "m", nil)
	require.NoError(t, err)
	assert.Equal(t, checkNames(fixed), checkNames(after))
	assertAllOK(t, after)
	assert.Contains(t, checkOf(t, after, "pgvector").Detail, "in this database", "created once, the extension stays")
	assert.Contains(t, checkOf(t, after, "pg_search").Detail, "in this database")
}

// RequireSearchExtension is the doctor's check for a process that opens the
// database without the doctor: the same words, as one error — and nothing
// once the extension is there.
func TestRequireSearchExtension(t *testing.T) {
	dsn := scratch(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	err = RequireSearchExtension(t.Context(), pool)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pg_search "+searchVersionOn(t, pool)+" is on the server but not created in this database")
	assert.Contains(t, err.Error(), "capsa doctor --fix")
	require.NoError(t, MigrateUp(t.Context(), dsn, nil))
	assert.NoError(t, RequireSearchExtension(t.Context(), pool), "made by the step every process passes")
}

// searchVersionOn is the pg_search the server could create.
func searchVersionOn(t *testing.T, q queryer) string {
	t.Helper()
	var version string
	require.NoError(t, q.QueryRow(t.Context(), `SELECT default_version FROM pg_available_extensions WHERE name = $1`, SearchExtension).Scan(&version))
	return version
}

// A database that capsa 0.1.0 sealed is not ready: the server refuses to
// start on a sealed value, and the doctor says so with the count and the way
// out — with a provider configured or without. The count and the words are
// the store's, passed in as the command does (cmd/capsa/doctor.go); nil
// skips the check, for a caller that has no store.
func TestDoctorRefusesASealedDatabase(t *testing.T) {
	ctx := t.Context()
	dsn := scratch(t)
	ready, err := Doctor(ctx, dsn, true, nil, "m", sealedCheck)
	require.NoError(t, err)
	require.True(t, ready.Ready)
	assert.NotContains(t, checkNames(ready), "content", "nothing is sealed yet")

	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
	var bundle string
	require.NoError(t, conn.QueryRow(ctx, `INSERT INTO memory_bundles (slug, title, okf_version, settings) VALUES ('kb', 'kb', '0.3', '{}') RETURNING id`).Scan(&bundle))
	// A concept in its sealed form: the count looks for the prefix, the
	// doctor has no key and reads nothing.
	_, err = conn.Exec(ctx, `INSERT INTO memory_concepts (bundle_id, path, type, title, description, tags, status, frontmatter, body, content, content_hash, created_by)
		VALUES ($1, 'notes/a', 'Note', 'enc1:k:AAAA', '', '{}', 'stable', '{}', 'enc1:k:AAAA', 'enc1:k:AAAA', 'x', 'test')`, bundle)
	require.NoError(t, err)

	for _, model := range []string{"", "m"} {
		reported, err := Doctor(ctx, dsn, false, nil, model, sealedCheck)
		require.NoError(t, err)
		assert.False(t, reported.Ready, "the server cannot start against this database (model %q)", model)
		content := checkOf(t, reported, "content")
		assert.Equal(t, StatusFailed, content.Status)
		assert.Equal(t, store.SealedContentDetail(3), content.Detail, "the title, the body and the content: the store's count")
		assert.Equal(t, store.SealedContentFix, content.Fix)
		assert.Contains(t, content.Fix, "`capsa decrypt --yes`", "the way out is named")
	}

	skipped, err := Doctor(ctx, dsn, false, nil, "m", nil)
	require.NoError(t, err)
	assert.True(t, skipped.Ready, "without the check there is nothing to say")
	assert.NotContains(t, checkNames(skipped), "content")
}

// sealedCheck is the content check the command passes: the store's count
// over its one list of content columns, said with the shared words.
func sealedCheck(ctx context.Context, conn *pgx.Conn) (*Check, error) {
	counts, err := store.CountContentOn(ctx, conn)
	if err != nil {
		return nil, err
	}
	if counts.Sealed == 0 {
		return nil, nil
	}
	return &Check{Name: "content", Status: StatusFailed, Detail: store.SealedContentDetail(counts.Sealed), Fix: store.SealedContentFix}, nil
}

// no model is configured, no vector is "of no recorded model" to anybody.
func TestDoctorWarnsWhileChunksHaveNoRecordedModel(t *testing.T) {
	ctx := t.Context()
	dsn := scratch(t)
	ready, err := Doctor(ctx, dsn, true, nil, "m", nil)
	require.NoError(t, err)
	require.True(t, ready.Ready)
	assert.NotContains(t, checkNames(ready), "embedding model", "nothing is stored yet")

	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	defer func() { _ = conn.Close(context.Background()) }()
	var bundle string
	require.NoError(t, conn.QueryRow(ctx, `INSERT INTO memory_bundles (slug, title, okf_version, settings) VALUES ('kb', 'kb', '0.3', '{}') RETURNING id`).Scan(&bundle))
	var concept int64
	require.NoError(t, conn.QueryRow(ctx, `INSERT INTO memory_concepts (bundle_id, path, type, title, description, tags, status, frontmatter, body, content, content_hash, created_by)
		VALUES ($1, 'notes/a', 'Note', '', '', '{}', 'stable', '{}', '', '', 'x', 'test') RETURNING id`, bundle).Scan(&concept))
	// Two vectors: one of no recorded model (made before 000005), one stamped.
	vector := "'[1," + strings.Repeat("0,", 1022) + "0]'::halfvec(1024)"
	_, err = conn.Exec(ctx, `INSERT INTO memory_chunks (concept_id, ord, heading, text, embedding, embedding_model) VALUES ($1, 0, '', 'legacy', `+vector+`, NULL)`, concept)
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO memory_chunks (concept_id, ord, heading, text, embedding, embedding_model) VALUES ($1, 1, '', 'stamped', `+vector+`, 'm')`, concept)
	require.NoError(t, err)

	warned, err := Doctor(ctx, dsn, false, nil, "m", nil)
	require.NoError(t, err)
	assert.True(t, warned.Ready, "a warning does not stop the server")
	check := checkOf(t, warned, "embedding model")
	assert.Equal(t, StatusWarn, check.Status)
	assert.Equal(t, "1 chunks have no recorded embedding model; they are ranked as if made by m", check.Detail)
	assert.Equal(t, "run `capsa index` to record it; if the model was changed before this upgrade, run `capsa index` first and search again after", check.Fix)

	// Without a provider the count is not the doctor's question.
	none, err := Doctor(ctx, dsn, false, nil, "", nil)
	require.NoError(t, err)
	assert.NotContains(t, checkNames(none), "embedding model")

	// What `capsa index` does — stamps the model — ends the warning.
	_, err = conn.Exec(ctx, `UPDATE memory_chunks SET embedding_model = 'm' WHERE embedding IS NOT NULL AND embedding_model IS NULL`)
	require.NoError(t, err)
	fine, err := Doctor(ctx, dsn, false, nil, "m", nil)
	require.NoError(t, err)
	assert.NotContains(t, checkNames(fine), "embedding model", "nothing is left to record")
}

func TestDoctorBadURL(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
	}{
		{"not a url", "not-a-url"},
		{"empty", ""},
		{"another scheme", "mysql://user@localhost/capsa"},
		{"no host", "postgres:///capsa"},
		{"an invalid escape", "postgres://user@localhost/capsa%zz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := Doctor(t.Context(), tt.dsn, true, nil, "m", nil)
			require.NoError(t, err, "the report comes back whatever is found")
			assert.False(t, report.Ready)
			require.Len(t, report.Checks, 1, "nothing is examined on a bad url: %+v", report.Checks)
			c := report.Checks[0]
			assert.Equal(t, "database url", c.Name)
			assert.Equal(t, StatusFailed, c.Status)
			assert.Contains(t, c.Detail, "postgres://")
			// The fix is a postgres url to go by.
			fix, err := url.Parse(c.Fix)
			require.NoError(t, err)
			assert.Equal(t, "postgres", fix.Scheme)
		})
	}
}

func TestDoctorMissingDatabase(t *testing.T) {
	u := instance(t)
	name := "capsa_missing_" + time.Now().Format("20060102T150405.000000000")
	u.Path = "/" + name

	report, err := Doctor(t.Context(), u.String(), false, nil, "m", nil)
	require.NoError(t, err)
	assert.False(t, report.Ready)
	assert.Equal(t, []string{"connect"}, checkNames(report), "nothing else is examined when the database does not answer")
	c := checkOf(t, report, "connect")
	assert.Equal(t, StatusFailed, c.Status)
	assert.Contains(t, c.Detail, "does not exist")
	assert.Contains(t, c.Fix, "CREATE DATABASE "+name)
	assert.Contains(t, c.Fix, "does not exist")
	assertMasked(t, c, u)
	assertNoPassword(t, report, u)
}

func TestDoctorWrongPassword(t *testing.T) {
	u := instance(t)
	wrong := "wrong-" + time.Now().Format("20060102T150405.000000000")
	u.User = url.UserPassword(u.User.Username(), wrong)

	report, err := Doctor(t.Context(), u.String(), false, nil, "m", nil)
	require.NoError(t, err)
	assert.False(t, report.Ready)
	assert.Equal(t, []string{"connect"}, checkNames(report))
	c := checkOf(t, report, "connect")
	assert.Equal(t, StatusFailed, c.Status)
	assert.Contains(t, c.Fix, "password")
	assert.Contains(t, c.Fix, "wrong")
	assertMasked(t, c, u)
	assertNoPassword(t, report, u)
}

// assertRoleRefused checks the role check of a report made as a role that may
// not create tables, and that the report does not echo the role's password.
func assertRoleRefused(t *testing.T, report Report, u *url.URL) {
	t.Helper()
	role := u.User.Username()
	assert.Equal(t, StatusOK, checkOf(t, report, "connect").Status, "the role connects: connecting is not the problem")
	assertMasked(t, checkOf(t, report, "connect"), u)
	c := checkOf(t, report, "role")
	assert.Equal(t, StatusFailed, c.Status)
	assert.Contains(t, c.Detail, role)
	assert.Contains(t, c.Fix, "GRANT")
	assert.Contains(t, c.Fix, "TO "+role)
	assertNoPassword(t, report, u)
	raw, err := json.Marshal(report)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), rolePassword, "the report never echoes the role's password")
}

// A role that may connect but not create tables is told what to grant: the
// doctor looks at the database the way the server will use it. Making the role
// needs a superuser; without one the test is skipped.
func TestDoctorRoleWithoutCreate(t *testing.T) {
	ctx := t.Context()
	u := instance(t)
	dsn := u.String()
	require.NoError(t, EnsureDatabase(ctx, dsn))
	name := strings.TrimPrefix(u.Path, "/")
	role := fmt.Sprintf("capsa_nocreate_%d", time.Now().UnixNano())
	// Cleanups run last-registered first: the database must go before the
	// role, which holds a privilege on it and cannot be dropped meanwhile.
	t.Cleanup(func() { dropRole(t, u, role) })
	t.Cleanup(func() { dropDatabase(t, u) })

	admin := connect(t, dsn)
	var super bool
	require.NoError(t, admin.QueryRow(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&super))
	if !super {
		t.Skip("the test user is not a superuser: roles cannot be made here")
	}
	// A throwaway role; the password is a constant of this file, not a secret.
	_, err := admin.Exec(ctx, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" LOGIN PASSWORD '"+rolePassword+"'")
	require.NoError(t, err)
	_, err = admin.Exec(ctx, "GRANT CONNECT ON DATABASE "+pgx.Identifier{name}.Sanitize()+" TO "+pgx.Identifier{role}.Sanitize())
	require.NoError(t, err)
	asRole := *u
	asRole.User = url.UserPassword(role, rolePassword)
	bare(t, dsn)

	// Without pgvector in the database, the role can create neither it nor
	// the tables: both extensions say so, and name a superuser as the way
	// out.
	err = MigrateUp(ctx, asRole.String(), slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "superuser")

	report, err := Doctor(ctx, asRole.String(), true, nil, "m", nil)
	require.NoError(t, err)
	assert.False(t, report.Ready)
	assert.Equal(t, []string{"connect", "postgresql", "pgvector", "pg_search", "role"}, checkNames(report),
		"the schema is not applied while the role cannot create tables")
	pgvector := checkOf(t, report, "pgvector")
	assert.Equal(t, StatusFailed, pgvector.Status)
	assert.Contains(t, pgvector.Detail, "creating it failed", "--fix tried and could not")
	assert.Contains(t, pgvector.Fix, "may not create the extension")
	pgsearch := checkOf(t, report, "pg_search")
	assert.Equal(t, StatusFailed, pgsearch.Status)
	assert.Contains(t, pgsearch.Detail, "creating it failed")
	assert.Contains(t, pgsearch.Fix, "may not create the extension")
	assertRoleRefused(t, report, &asRole)

	// With both extensions in place (CASCADE brings pgvector), the role is
	// the one thing in the way: pg_search is a superuser's to create — it is
	// not a trusted extension — but not to use.
	_, err = admin.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_search CASCADE`)
	require.NoError(t, err)

	report, err = Doctor(ctx, asRole.String(), false, nil, "m", nil)
	require.NoError(t, err)
	assert.False(t, report.Ready)
	assert.Equal(t, []string{"connect", "postgresql", "pgvector", "pg_search", "role"}, checkNames(report),
		"the schema is not applied while the role cannot create tables")
	assert.Equal(t, StatusOK, checkOf(t, report, "pgvector").Status)
	assert.Equal(t, StatusOK, checkOf(t, report, "pg_search").Status)
	assert.Contains(t, checkOf(t, report, "pg_search").Detail, "may not read shared_preload_libraries", "the setting is a superuser's; the role is not asked")
	assert.False(t, relationExists(t, admin, "memory_bundles"), "nothing was applied")
}

func TestPgvectorInstallFix(t *testing.T) {
	tests := []struct {
		name  string
		major int
		host  string
		want  []string
	}{
		{"a local server, by name", 16, "localhost", []string{"postgresql-16-pgvector", "paradedb/paradedb:0.27.1-pg16", "pg_search too", "doctor --fix"}},
		{"a local server, by address", 17, "127.0.0.1", []string{"postgresql-17-pgvector", "paradedb/paradedb:0.27.1-pg17"}},
		{"a local server, by IPv6 address", 16, "::1", []string{"postgresql-16-pgvector", "brew install pgvector"}},
		{"a local server, by a .local name", 14, "db.mac.local", []string{"postgresql-14-pgvector", "paradedb/paradedb:0.27.1-pg17", "doctor --fix"}},
		{"supabase has it built in", 16, "db.example.supabase.co", []string{"built in", "CREATE EXTENSION vector;"}},
		{"supabase, the .com spelling", 16, "db.example.supabase.com", []string{"built in", "CREATE EXTENSION vector;"}},
		{"supabase, the local development host", 16, "db.supabase.local", []string{"built in"}},
		{"neon has it built in", 16, "db.example.neon.tech", []string{"Neon", "CREATE EXTENSION vector;"}},
		{"a remote server", 15, "db.example.com", []string{"administrator", "postgresql-15-pgvector", "dnf install pgvector_15", "RDS", "pg_search", "paradedb/paradedb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pgvectorInstallFix(tt.major, tt.host)
			for _, want := range tt.want {
				assert.Contains(t, got, want)
			}
		})
	}
}

// The connect check says why the server refused, by SQLSTATE, and what to do
// — and repeats the database's name where it helps.
func TestConnectFixAndDetail(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"no database error behind it", errors.New("dial tcp: connection refused"), []string{"check the host, port and sslmode", "CREATE DATABASE capsa"}},
		{"a wrong password", &pgconn.PgError{Code: "28P01", Message: "password authentication failed"}, []string{"password of CAPSA_DATABASE_URL is wrong"}},
		{"no such database", &pgconn.PgError{Code: "3D000", Message: `database "capsa" does not exist`}, []string{"CREATE DATABASE capsa"}},
		{"pg_hba rejects the connection", &pgconn.PgError{Code: "28000", Message: "no pg_hba.conf entry"}, []string{"pg_hba.conf"}},
		{"any other database error", &pgconn.PgError{Code: "08P01", Message: "protocol violation"}, []string{"check the host, port and sslmode"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := connectFix(pgErrorOf(tt.err), "capsa")
			for _, want := range tt.want {
				assert.Contains(t, got, want)
			}
		})
	}

	// pgx keeps the server's answer to itself: its message ends with the
	// SQLSTATE, and the check reads it from there.
	wrapped := errors.New(`failed to connect to ` + "`" + `host=db user=capsa database=capsa` + "`" + `: ...: password authentication failed for user "capsa" (SQLSTATE 28P01)`)
	pgErr := pgErrorOf(wrapped)
	require.NotNil(t, pgErr)
	assert.Equal(t, "28P01", pgErr.Code)
	assert.Contains(t, connectFix(pgErr, "capsa"), "password of CAPSA_DATABASE_URL is wrong")
	assert.Equal(t, wrapped.Error(), connectDetail(wrapped), "no better message than the error's own")
	assert.Equal(t, "password authentication failed", connectDetail(&pgconn.PgError{Code: "28P01", Message: "password authentication failed"}), "the server's message, not pgx's")
	assert.Nil(t, pgErrorOf(errors.New("dial tcp: connection refused")))
	assert.Equal(t, "dial tcp: connection refused", connectDetail(errors.New("dial tcp: connection refused")))
}

func TestServerMajor(t *testing.T) {
	for num, want := range map[string]int{"160003": 16, "130000": 13, "90500": 90} {
		major, err := serverMajor(num)
		require.NoError(t, err, num)
		assert.Equal(t, want, major, num)
	}
	_, err := serverMajor("sixteen")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sixteen")
}

func TestMasked(t *testing.T) {
	u, err := url.Parse("postgres://capsa:s3cret@db:5432/capsa?sslmode=disable")
	require.NoError(t, err)
	shown := *u
	shown.User = url.UserPassword("capsa", "***")
	assert.Equal(t, "postgres://capsa:s3cret@db:5432/capsa?sslmode=disable", u.String())
	assert.NotContains(t, masked(&shown), "s3cret")
	assert.Contains(t, masked(&shown), "capsa:***@db:5432/capsa?sslmode=disable", "the asterisks as they are, not percent-encoded")
}

func TestReportAdd(t *testing.T) {
	r := Report{Ready: true}
	r.add(Check{Name: "connect", Status: StatusOK, Detail: "fine"})
	assert.True(t, r.Ready, "an ok check leaves the report ready")
	r.add(Check{Name: "pgvector", Status: StatusFailed, Detail: "missing", Fix: "install"})
	assert.False(t, r.Ready, "one failed check and the server cannot start")
	assert.Len(t, r.Checks, 2)
}

func TestCreateExtensionFix(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"the role may not", &pgconn.PgError{Code: "42501"}, "may not create the extension"},
		{"the files are missing", &pgconn.PgError{Code: "58P01"}, "files are missing"},
		{"any other database error", &pgconn.PgError{Code: "53300"}, "superuser: CREATE EXTENSION vector;"},
		{"not a database error", errors.New("boom"), "superuser: CREATE EXTENSION vector;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, createExtensionFix(tt.err), tt.want)
		})
	}
}

func TestPgMessage(t *testing.T) {
	pgErr := &pgconn.PgError{Message: "relation does not exist"}
	assert.Equal(t, "relation does not exist", pgMessage(pgErr))
	assert.Equal(t, "relation does not exist", pgMessage(fmt.Errorf("migrate up: %w", pgErr)), "found through the chain")
	assert.Equal(t, "boom", pgMessage(errors.New("boom")))
}

func TestPgsearchInstallFix(t *testing.T) {
	tests := []struct {
		name  string
		major int
		host  string
		want  []string
	}{
		{"a local server, by name", 17, "localhost", []string{"install pg_search (ParadeDB) on this server", "github.com/paradedb/paradedb/releases", "shared_preload_libraries", "paradedb/paradedb:0.27.1-pg17", "doctor --fix"}},
		{"a local server, by address", 16, "127.0.0.1", []string{"on this server", "paradedb/paradedb:0.27.1-pg16"}},
		{"a local server, by IPv6 address", 15, "::1", []string{"on this server", "paradedb/paradedb:0.27.1-pg15", "restart"}},
		{"a local server, by a .local name", 18, "db.mac.local", []string{"on this server", "paradedb/paradedb:0.27.1-pg18"}},
		{"a server ParadeDB has no package for", 14, "localhost", []string{"PostgreSQL 15 and newer only", "build pg_search from source"}},
		{"a remote server", 17, "db.example.com", []string{"ask the server's administrator", "shared_preload_libraries"}},
		{"a managed host: nothing is claimed", 17, "db.example.supabase.co", []string{"ask the server's administrator"}},
		{"a managed host: nothing is claimed, Neon", 17, "db.example.neon.tech", []string{"ask the server's administrator"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pgsearchInstallFix(tt.major, tt.host)
			for _, want := range tt.want {
				assert.Contains(t, got, want)
			}
			if tt.major >= 15 && localHost(tt.host) {
				assert.Contains(t, got, "or use the "+searchImage(tt.major)+" Docker image")
			}
		})
	}
}

func TestPreloadFix(t *testing.T) {
	got := preloadFix(17)
	assert.Contains(t, got, "shared_preload_libraries = 'pg_search'")
	assert.Contains(t, got, "restart PostgreSQL")
	assert.Contains(t, got, "paradedb/paradedb:0.27.1-pg17")
	assert.Contains(t, got, "doctor --fix")
}

func TestPreloads(t *testing.T) {
	assert.True(t, preloads("pg_search"))
	assert.True(t, preloads("pg_search,pg_cron,pg_stat_statements"), "the ParadeDB image's value")
	assert.True(t, preloads("pg_cron, pg_search , pg_stat_statements"), "spaces are nothing")
	assert.False(t, preloads("pg_cron,pg_stat_statements"))
	assert.False(t, preloads(""))
	assert.False(t, preloads("pg_search_extra"), "a longer name is another library")
}

func TestSearchImage(t *testing.T) {
	assert.Equal(t, "paradedb/paradedb:0.27.1-pg17", searchImage(17))
	assert.Equal(t, "paradedb/paradedb:0.27.1-pg15", searchImage(15))
	assert.Equal(t, "paradedb/paradedb:0.27.1-pg18", searchImage(18))
	assert.Equal(t, searchImageTag, searchImage(14), "no package for it: the pinned tag as the example")
}

func TestCreateSearchExtensionFix(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"the role may not", &pgconn.PgError{Code: "42501"}, "may not create the extension"},
		{"the files are missing", &pgconn.PgError{Code: "58P01"}, "files are missing"},
		{"any other database error", &pgconn.PgError{Code: "53300"}, "superuser: CREATE EXTENSION pg_search CASCADE;"},
		{"not a database error", errors.New("boom"), "superuser: CREATE EXTENSION pg_search CASCADE;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, createSearchExtensionFix(tt.err), tt.want)
		})
	}
}
