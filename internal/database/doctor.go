package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Status is how a check came out.
type Status string

// The statuses of the doctor's checks.
const (
	StatusOK Status = "ok"
	// StatusFailed: the server cannot start against this database.
	StatusFailed Status = "failed"
	// StatusWarn: the server starts, and something is off that an operator
	// should know — it does not make the report not ready.
	StatusWarn Status = "warn"
)

// Check is one line of the doctor's report.
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
	// Fix is what to do about it, when the status is not ok.
	Fix string `json:"fix,omitempty"`
}

// Report is what the doctor found. Ready means the server can start against
// this database as it is.
type Report struct {
	Checks []Check `json:"checks"`
	Ready  bool    `json:"ready"`
}

func (r *Report) add(c Check) {
	r.Checks = append(r.Checks, c)
	if c.Status == StatusFailed {
		r.Ready = false
	}
}

// ContentCheck examines a database for the values a capsa 0.1.0 database
// holds sealed, over the connection the doctor examines it with, and returns
// the check to add — or nil when there are none. The store's count and words
// come in through it (cmd/capsa wires them): Doctor takes it as a parameter
// because this package is what the store's tests build on, and a direct
// import would be a cycle there.
type ContentCheck func(ctx context.Context, conn *pgx.Conn) (*Check, error)

// sqlstateRe pulls the SQLSTATE out of a pgx connect error message.
var sqlstateRe = regexp.MustCompile(`SQLSTATE ([0-9A-Z]{5})`)

// MinVectorVersion is the pgvector the schema needs: halfvec arrived in 0.7.0.
const MinVectorVersion = "0.7.0"

// Doctor examines the database the way the server will use it: reachable,
// PostgreSQL 13 or newer, the pgvector and pg_search extensions present on
// the server, new enough, created in this database (pg_search preloaded by
// the server too), and this role allowed to create tables. With fix it
// creates an extension when the server has it and the role may.
// model is the configured embedding model's name — "" when no provider is
// configured. content is the check for values a capsa 0.1.0 database holds
// sealed (ContentCheck; nil skips it): found, the report is not ready, with
// the way out, because the server refuses to start on them. With a model and
// chunks of no recorded model (made before the identity was kept), they are
// ranked as if that model made them, and the report says how many and what
// to run. The report comes back whatever is found; the error is for failures
// of the examination itself.
func Doctor(ctx context.Context, dsn string, fix bool, logger *slog.Logger, model string, content ContentCheck) (Report, error) {
	r := Report{Ready: true}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		r.add(Check{Name: "database url", Status: StatusFailed, Detail: "CAPSA_DATABASE_URL must be a postgres:// URL", //nolint:gosec // G101: the placeholder in the example is not a credential
			Fix: "postgres://user:password@host:5432/capsa?sslmode=disable"})
		return r, nil
	}
	// Never echo the password back.
	safe := *u
	if _, set := safe.User.Password(); set {
		safe.User = url.UserPassword(safe.User.Username(), "***")
	}
	database := strings.TrimPrefix(u.Path, "/")

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		r.add(Check{Name: "connect", Status: StatusFailed,
			Detail: masked(&safe) + ": " + connectDetail(err),
			Fix:    connectFix(pgErrorOf(err), database)})
		return r, nil
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	r.add(Check{Name: "connect", Status: StatusOK, Detail: masked(&safe)})

	var version string
	if err := conn.QueryRow(ctx, `SHOW server_version_num`).Scan(&version); err != nil {
		return r, fmt.Errorf("read the PostgreSQL version: %w", err)
	}
	major, err := serverMajor(version)
	if err != nil {
		return r, err
	}
	var full string
	_ = conn.QueryRow(ctx, `SHOW server_version`).Scan(&full)
	if major < 13 {
		r.add(Check{Name: "postgresql", Status: StatusFailed, Detail: full,
			Fix: "PostgreSQL 13 or newer is needed (pgvector, gen_random_uuid): upgrade the server"})
	} else {
		r.add(Check{Name: "postgresql", Status: StatusOK, Detail: full})
	}

	// Is pgvector on the server at all? default_version is what the server
	// could create, installed_version what this database has (NULL: none).
	var available string
	var installed *string
	err = conn.QueryRow(ctx, `SELECT default_version, installed_version FROM pg_available_extensions WHERE name = 'vector'`).
		Scan(&available, &installed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		r.add(Check{Name: "pgvector", Status: StatusFailed, Detail: "the pgvector extension is not installed on this PostgreSQL server",
			Fix: pgvectorInstallFix(major, u.Hostname())})
	case err != nil:
		return r, fmt.Errorf("list the available extensions: %w", err)
	case older(available, MinVectorVersion):
		r.add(Check{Name: "pgvector", Status: StatusFailed, Detail: "pgvector " + available + " on the server; capsa needs " + MinVectorVersion + " or newer (halfvec)",
			Fix: "install a newer pgvector on the server (the packages below), then ALTER EXTENSION vector UPDATE"})
	case installed == nil:
		c := Check{Name: "pgvector", Status: StatusFailed, Detail: "pgvector " + available + " is on the server but not created in this database"}
		if fix {
			if _, err := conn.Exec(ctx, `CREATE EXTENSION vector`); err != nil {
				c.Fix = createExtensionFix(err)
				c.Detail += ": creating it failed (" + pgMessage(err) + ")"
			} else {
				c.Status, c.Detail = StatusOK, "pgvector "+available+" created in this database"
				if logger != nil {
					logger.Info("capsa: doctor created the pgvector extension", "version", available)
				}
			}
		} else {
			c.Fix = "run `capsa doctor --fix`, or as a superuser once: CREATE EXTENSION vector;"
		}
		r.add(c)
	case older(*installed, MinVectorVersion):
		r.add(Check{Name: "pgvector", Status: StatusFailed, Detail: "pgvector " + *installed + " is created here; capsa needs " + MinVectorVersion + " or newer",
			Fix: "with pgvector " + available + " on the server, run as a superuser: ALTER EXTENSION vector UPDATE;"})
	default:
		r.add(Check{Name: "pgvector", Status: StatusOK, Detail: "pgvector " + *installed + " in this database"})
	}

	// The word search's extension, beside pgvector: the same questions, and
	// one more — the server must preload its library.
	search, err := searchCheck(ctx, conn, fix, logger, major, u.Hostname())
	if err != nil {
		return r, err
	}
	r.add(search)

	var mayCreate bool
	if err := conn.QueryRow(ctx, `SELECT has_database_privilege(current_user, current_database(), 'CREATE')`).Scan(&mayCreate); err != nil {
		return r, fmt.Errorf("check the database privileges: %w", err)
	}
	var role string
	_ = conn.QueryRow(ctx, `SELECT current_user`).Scan(&role)
	if mayCreate {
		r.add(Check{Name: "role", Status: StatusOK, Detail: role + " may create tables in this database"})
	} else {
		r.add(Check{Name: "role", Status: StatusFailed, Detail: role + " may not create tables in this database",
			Fix: "as a superuser: GRANT ALL ON DATABASE " + database + " TO " + role + "; and GRANT pg_read_all_data, pg_write_all_data TO " + role + " on PostgreSQL 15 or newer, or make the role the database owner"})
	}

	if r.Ready {
		// The schema itself: does it apply, and is it current?
		if err := MigrateUp(ctx, dsn, logger); err != nil {
			r.add(Check{Name: "schema", Status: StatusFailed, Detail: pgMessage(err),
				Fix: "if the migrations ledger is dirty (a run interrupted halfway), inspect schema_migrations and force the version back once you have checked the database: see the capsa README"})
		} else {
			r.add(Check{Name: "schema", Status: StatusOK, Detail: "migrations applied"})
			// Values a capsa 0.1.0 database holds sealed: the server refuses
			// to start on them, so the report is not ready and says the way
			// out. The count and the words are the store's, passed in
			// (ContentCheck): this package is what the store's tests build
			// on, and cannot import them back.
			if content != nil {
				check, err := content(ctx, conn)
				if err != nil {
					return r, fmt.Errorf("check the sealed content: %w", err)
				}
				if check != nil {
					r.add(*check)
				}
			}
			if model != "" {
				// Vectors made before the model was recorded per chunk are
				// ranked as if the configured model made them — in the
				// common case it is the same model — and stay so until
				// `capsa index` has made them again with a name. Counted:
				// the number is what tells an operator how far the run is.
				var unrecorded int
				if err := conn.QueryRow(ctx, `SELECT count(*) FROM memory_chunks WHERE embedding IS NOT NULL AND embedding_model IS NULL`).Scan(&unrecorded); err != nil {
					return r, fmt.Errorf("count the chunks of no recorded model: %w", err)
				}
				if unrecorded > 0 {
					r.add(Check{Name: "embedding model", Status: StatusWarn,
						Detail: fmt.Sprintf("%d chunks have no recorded embedding model; they are ranked as if made by %s", unrecorded, model),
						Fix:    "run `capsa index` to record it; if the model was changed before this upgrade, run `capsa index` first and search again after"})
				}
			}
		}
	}
	return r, nil
}

// serverMajor reads the major version out of PostgreSQL's version number
// (show server_version_num: 160003 for 16.3).
func serverMajor(versionNum string) (int, error) {
	var major int
	if _, err := fmt.Sscanf(versionNum, "%2d", &major); err != nil {
		return 0, fmt.Errorf("parse the PostgreSQL version %q: %w", versionNum, err)
	}
	return major, nil
}

// pgErrorOf returns the server's answer behind a connect failure, when there
// is one: a database error as pgx wraps it, or the SQLSTATE its message ends
// with when it does not unwrap.
func pgErrorOf(err error) *pgconn.PgError {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr
	}
	if m := sqlstateRe.FindStringSubmatch(err.Error()); len(m) == 2 {
		return &pgconn.PgError{Code: m[1], Message: err.Error()}
	}
	return nil
}

// connectDetail is what the connect check shows of the failure: the server's
// message when there is one, the error otherwise.
func connectDetail(err error) string {
	if pgErr := pgErrorOf(err); pgErr != nil {
		return pgErr.Message
	}
	return err.Error()
}

// connectFix says what to do about a refused connection, by the SQLSTATE the
// server answered with; database is the name in the URL, for the messages
// that repeat it.
func connectFix(pgErr *pgconn.PgError, database string) string {
	generic := "check the host, port and sslmode of CAPSA_DATABASE_URL, and that the database exists (CREATE DATABASE " + database +
		"); for a local setup, docker compose up -d postgres"
	if pgErr == nil {
		return generic
	}
	switch pgErr.Code {
	case "28P01": // invalid_password
		return "the password of CAPSA_DATABASE_URL is wrong"
	case "3D000": // invalid_catalog_name
		return "the database does not exist: CREATE DATABASE " + database + "; or point CAPSA_DATABASE_URL at the right one"
	case "28000": // invalid_authorization_specification
		return "pg_hba.conf rejects this connection (host/user/auth method): check the server's pg_hba.conf and sslmode"
	}
	return generic
}

// masked renders a URL whose password was replaced by "***": url.String
// would percent-encode the asterisks.
func masked(u *url.URL) string {
	return strings.ReplaceAll(u.String(), "%2A%2A%2A", "***")
}

// pgvectorInstallFix is how to get pgvector onto the server, by environment.
func pgvectorInstallFix(major int, host string) string {
	pkg := "postgresql-" + strconv.Itoa(major) + "-pgvector"
	local := localHost(host)
	switch {
	case strings.HasSuffix(host, "supabase.co") || strings.HasSuffix(host, "supabase.com") || host == "db.supabase.local":
		return "pgvector is built in: nothing to install, but run CREATE EXTENSION vector; as a superuser if the role cannot"
	case strings.HasSuffix(host, ".neon.tech"):
		return "pgvector is built in on Neon: nothing to install; run CREATE EXTENSION vector; if the role cannot"
	case !local:
		return "ask the server's administrator to install pgvector (https://github.com/pgvector/pgvector): Debian/Ubuntu `apt install " + pkg +
			"`, RHEL/Rocky `dnf install pgvector_" + strconv.Itoa(major) + "`; managed clouds (RDS, Cloud SQL, Azure) ship it and need only CREATE EXTENSION vector — and capsa needs pg_search beside it, which the same administrator installs (https://github.com/paradedb/paradedb);"
	}
	return "install pgvector on this server: Debian/Ubuntu `sudo apt install " + pkg + "`, Homebrew `brew install pgvector`, " +
		"or use the " + searchImage(major) + " Docker image, which has pg_search too (docker-compose.yml in the capsa repo does); then `capsa doctor --fix`"
}

// createExtensionFix says why CREATE EXTENSION failed and what to do.
func createExtensionFix(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case "42501": // insufficient_privilege
			return "this role may not create the extension: run once as a superuser `CREATE EXTENSION vector;` in this database, or ALTER ROLE ... SUPERUSER is not needed beyond that"
		case "58P01": // undefined_file
			return "the extension's files are missing on the server (the control file is listed but the library is not): reinstall the pgvector package"
		}
	}
	return "run once as a superuser: CREATE EXTENSION vector;"
}

// older reports whether version a sorts below b as dotted numbers (0.7.11 > 0.7.2).
func older(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			_, _ = fmt.Sscanf(as[i], "%d", &x)
		}
		if i < len(bs) {
			_, _ = fmt.Sscanf(bs[i], "%d", &y)
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func pgMessage(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Message
	}
	return err.Error()
}
