package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The word search runs on pg_search (ParadeDB): beside pgvector, the second
// extension capsa requires. This file is its check — the doctor's line, and
// the same words for every door that opens the database without the doctor
// (Config.NewRepo) — and the fixes by platform.

// SearchExtension is the extension's name in the catalogue.
const SearchExtension = "pg_search"

// MinSearchVersion is the pg_search the word search needs: the `|||`
// operator and pdb.score over a `USING paradedb` index, as 0.27 has them.
const MinSearchVersion = "0.27.0"

// searchRequirement is the one sentence of what capsa needs from its
// database — the requirement line of the README.
const searchRequirement = "capsa needs PostgreSQL 15+ with pgvector 0.7+ and pg_search 0.27+ (ParadeDB)"

// searchImageTag is the ParadeDB image the compose file and CI run: one
// pinned tag everywhere. The requirement line is the contract; the tag is
// what capsa itself is tested on.
const searchImageTag = "paradedb/paradedb:0.27.1-pg17"

// searchImage is the ParadeDB image for a server of that major version when
// ParadeDB publishes one for it (15 to 18 on 2026-12-04), else the pinned tag
// as an example.
func searchImage(major int) string {
	if major >= 15 && major <= 18 {
		return "paradedb/paradedb:0.27.1-pg" + strconv.Itoa(major)
	}
	return searchImageTag
}

// queryer is what a pool and one connection have in common: the check runs
// over either.
type queryer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// searchCheck examines the word search's extension the way the server will
// use it: on the server, new enough, preloaded by the server, created in
// this database. With fix it creates the extension when the server has it
// and the role may (CASCADE creates pgvector too, which it requires). major
// is the server's major version and host the host of the URL, for the fixes
// by platform.
func searchCheck(ctx context.Context, q queryer, fix bool, logger *slog.Logger, major int, host string) (Check, error) {
	// default_version is what the server could create, installed_version
	// what this database has (NULL: none).
	var available string
	var installed *string
	err := q.QueryRow(ctx, `SELECT default_version, installed_version FROM pg_available_extensions WHERE name = $1`, SearchExtension).
		Scan(&available, &installed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Check{Name: SearchExtension, Status: StatusFailed,
			Detail: "the pg_search extension (ParadeDB) is not installed on this PostgreSQL server",
			Fix:    pgsearchInstallFix(major, host)}, nil
	case err != nil:
		return Check{}, fmt.Errorf("list the available extensions: %w", err)
	case older(available, MinSearchVersion):
		return Check{Name: SearchExtension, Status: StatusFailed,
			Detail: "pg_search " + available + " on the server; capsa needs " + MinSearchVersion + " or newer",
			Fix:    "install a newer pg_search on the server (the packages in the README's install rows), then ALTER EXTENSION pg_search UPDATE"}, nil
	}
	// The library is loaded by the server at its start: an extension created
	// in a database cannot work without it, and cannot be made either. The
	// setting is a superuser's to read (PGC_SUSET): a role that may not is
	// not asked about it — the extension can only have been created, and can
	// only work, with the library loaded — and the report says so.
	preloaded, err := preloadsSearch(ctx, q)
	if err != nil {
		return Check{}, err
	}
	if preloaded != nil && !*preloaded {
		return Check{Name: SearchExtension, Status: StatusFailed,
			Detail: "pg_search " + available + " is on the server, but its library is not preloaded: shared_preload_libraries does not name pg_search",
			Fix:    preloadFix(major)}, nil
	}
	switch {
	case installed == nil:
		c := Check{Name: SearchExtension, Status: StatusFailed, Detail: "pg_search " + available + " is on the server but not created in this database"}
		if fix {
			if _, err := q.Exec(ctx, `CREATE EXTENSION `+SearchExtension+` CASCADE`); err != nil {
				c.Fix = createSearchExtensionFix(err)
				c.Detail += ": creating it failed (" + pgMessage(err) + ")"
			} else {
				c.Status, c.Detail = StatusOK, "pg_search "+available+" created in this database, with the pgvector it requires"
				if logger != nil {
					logger.Info("capsa: doctor created the pg_search extension", "version", available)
				}
			}
		} else {
			c.Fix = "run `capsa doctor --fix`, or as a superuser once in this database: CREATE EXTENSION pg_search CASCADE; (" + searchRequirement + ")"
		}
		return c, nil
	case older(*installed, MinSearchVersion):
		return Check{Name: SearchExtension, Status: StatusFailed,
			Detail: "pg_search " + *installed + " is created here; capsa needs " + MinSearchVersion + " or newer",
			Fix:    "with pg_search " + available + " on the server, run as a superuser: ALTER EXTENSION pg_search UPDATE;"}, nil
	}
	detail := "pg_search " + *installed + " in this database"
	if preloaded == nil {
		detail += "; this role may not read shared_preload_libraries, so the preload is not checked"
	}
	return Check{Name: SearchExtension, Status: StatusOK, Detail: detail}, nil
}

// preloadsSearch says whether the server preloads pg_search's library; nil
// when this role may not read the setting.
func preloadsSearch(ctx context.Context, q queryer) (*bool, error) {
	var list string
	if err := q.QueryRow(ctx, `SHOW shared_preload_libraries`).Scan(&list); err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "42501" { // insufficient_privilege
			return nil, nil
		}
		return nil, fmt.Errorf("read shared_preload_libraries: %w", err)
	}
	yes := preloads(list)
	return &yes, nil
}

// RequireSearchExtension answers whether the word search's extension is
// created in this database, new enough, with the doctor's own words when it
// is not — for a process that opens the database without the doctor
// (Config.NewRepo). It creates nothing: MigrateUp has done that where it
// could.
func RequireSearchExtension(ctx context.Context, db *pgxpool.Pool) error {
	major, host := 0, ""
	if cfg, err := pgxpool.ParseConfig(db.Config().ConnString()); err == nil {
		host = cfg.ConnConfig.Host
	}
	var version string
	if err := db.QueryRow(ctx, `SHOW server_version_num`).Scan(&version); err == nil {
		major, _ = serverMajor(version)
	}
	c, err := searchCheck(ctx, db, false, nil, major, host)
	if err != nil {
		return err
	}
	if c.Status != StatusOK {
		return fmt.Errorf("%s. %s", c.Detail, c.Fix)
	}
	return nil
}

// preloads says whether a shared_preload_libraries value (a comma-separated
// list) names pg_search.
func preloads(list string) bool {
	for name := range strings.SplitSeq(list, ",") {
		if strings.TrimSpace(name) == SearchExtension {
			return true
		}
	}
	return false
}

// localHost says whether the database is on this machine: the fix is then
// one this user can run.
func localHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local")
}

// pgsearchInstallFix is how to get pg_search onto the server, by
// environment. The platforms are ParadeDB's own list (docs.paradedb.com,
// "Run ParadeDB in a self-managed Postgres cluster", read 2026-12-04):
// prebuilt packages for PostgreSQL 15 and newer, from its GitHub Releases.
// Which managed PostgreSQL services other than those ParadeDB documents
// carry pg_search was not verified, and is not claimed.
func pgsearchInstallFix(major int, host string) string {
	packages := "the package for this server's platform from ParadeDB's GitHub Releases (https://github.com/paradedb/paradedb/releases; Debian 12/13, Ubuntu 24.04/26.04, RHEL 9/10, macOS 15/26)"
	if major < 15 {
		packages = "ParadeDB publishes packages for PostgreSQL 15 and newer only (this server is " + strconv.Itoa(major) + "): upgrade the server, or build pg_search from source"
	}
	after := "; then add pg_search to shared_preload_libraries in postgresql.conf, restart the server, and run `capsa doctor --fix`"
	if localHost(host) {
		return "install pg_search (ParadeDB) on this server: " + packages + after +
			" — or use the " + searchImage(major) + " Docker image, which has all of it (docker-compose.yml in the capsa repo does)"
	}
	return "ask the server's administrator to install pg_search (ParadeDB, https://github.com/paradedb/paradedb): " + packages + after +
		"; whether a managed PostgreSQL service carries it is that service's own documentation to read"
}

// preloadFix is what to do when the package is on the server and the
// library is not preloaded: a change to postgresql.conf that takes a
// superuser and a restart.
func preloadFix(major int) string {
	return "in postgresql.conf (SHOW config_file names it) add pg_search to shared_preload_libraries, keeping the libraries already listed — " +
		"shared_preload_libraries = 'pg_search' — and restart PostgreSQL; or use the " + searchImage(major) +
		" Docker image, which has it set; then `capsa doctor --fix`"
}

// createSearchExtensionFix says why CREATE EXTENSION pg_search failed and
// what to do. It is not a trusted extension (its control file: superuser =
// false, no trusted), so a role that is not a superuser cannot be the one.
func createSearchExtensionFix(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case "42501": // insufficient_privilege
			return "this role may not create the extension: run once as a superuser `CREATE EXTENSION pg_search CASCADE;` in this database"
		case "58P01": // undefined_file
			return "the extension's files are missing on the server (the control file is listed but the library is not): reinstall the pg_search package"
		}
	}
	return "run once as a superuser: CREATE EXTENSION pg_search CASCADE;"
}
