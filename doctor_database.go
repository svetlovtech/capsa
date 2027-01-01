package capsa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// doctorReachDatabaseFix is said when the database does not answer.
const doctorReachDatabaseFix = "check CAPSA_DATABASE_URL and that the PostgreSQL server runs"

// DoctorDatabase examines the database a connection string names the way a start of capsa uses it, and brings
// its ledger to the schema this binary carries as at every start: a pending migration is applied here, so fix is
// accepted and adds nothing. What an administrator does once — the two extensions, the library loaded — is
// verified and never done: a missing one is a failed check that names the command. The error is only for a report
// that could not be made; a database that does not answer is a failed check. No detail carries an address, and
// the report's is masked: an address may carry a password.
func DoctorDatabase(ctx context.Context, dsn string, fix bool, logger *slog.Logger, opts ...DoctorOption) (*Report, error) {
	if logger == nil {
		logger = slog.Default()
	}
	var cfg doctorConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	r := &Report{Checks: []Check{}, IndexesBuilt: []string{}}
	r.URL = maskURL(dsn)
	r.Mode = "writer"
	r.checkTransportDSN(dsn)
	if fix {
		logger.Debug("capsa: doctor --fix: nothing to fix by hand — a pending migration is applied as at every start")
	}
	db, err := postgres.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("the database's address %w", err)
	}
	defer func() { _ = db.Close() }()
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	facts, err := postgres.Inspect(reach, db)
	cancel()
	if err != nil {
		r.add("server", StatusFailed, "the database did not answer: "+firstLine(doorWord(err).Error()), doctorReachDatabaseFix)
		return r, nil
	}
	r.add("server", StatusOK, "reached: PostgreSQL "+facts.Version, "")
	if !r.checkExtensions(facts) || !r.checkLibrary(facts) {
		r.setReady()
		return r, nil
	}
	st, err := r.checkLedger(ctx, db)
	if err != nil {
		return nil, err
	}
	if st == nil {
		// The ledger check failed and said so: the rest reads a schema that is not this binary's.
		r.setReady()
		return r, nil
	}
	if err := r.checkSettings(ctx, db); err != nil {
		return nil, err
	}
	if err := r.checkIndex(ctx, db, cfg.width, cfg.half); err != nil {
		return nil, err
	}
	r.vectorsOf(ctx, st, cfg.identity)
	r.checkUsers(ctx, st)
	r.checkPlugins(ctx, st, cfg.plugins)
	r.setReady()
	return r, nil
}

// checkUsers is the `users` check: nobody who can sign in is a warning that
// names the command; ready stays true.
func (r *Report) checkUsers(ctx context.Context, st store.Users) {
	users, err := st.ListUsers(ctx)
	switch {
	case err != nil:
		r.add("users", StatusWarn, "the users could not be counted: "+storeCodeOf(err), "")
	case len(users) == 0:
		r.add("users", StatusWarn, "no user can sign in to the console", "run capsa user add --login NAME")
	default:
		r.add("users", StatusOK, fmt.Sprintf("%d users", len(users)), "")
	}
}

// checkPlugins is the `plugins` check: the plugins on, in the registry's order, as a server of this configuration
// answers — the console's rows where CAPSA_PLUGINS is unset, its list where it is set, and then no row is read. A
// plugin off is no failure: ready does not move. The console's rows that cannot be read are a warning naming the
// defaults a server then stands in.
func (r *Report) checkPlugins(ctx context.Context, st store.Plugins, configured []string) {
	const op = "plugins"
	stored := make(map[string]bool)
	if configured == nil {
		rows, err := st.PluginStates(ctx)
		if err != nil {
			r.add(op, StatusWarn, "the console's rows of the plugins could not be read: "+storeCodeOf(err)+
				"; a server stands in the defaults: "+pluginsDetail(nil, nil), "")
			return
		}
		for _, row := range rows {
			stored[row.ID] = row.Enabled
		}
	}
	r.add(op, StatusOK, pluginsDetail(configured, stored), "")
}

// pluginsDetail says the plugins on in the registry's order — `none on` under a list that names none — and names
// the variable where its list is the whole truth. Identifiers alone.
func pluginsDetail(configured []string, stored map[string]bool) string {
	on, fixed := plugin.Resolve(configured, stored)
	var names []string
	for _, p := range plugin.All {
		if on[p.ID] {
			names = append(names, p.ID)
		}
	}
	detail := "none on"
	if len(names) > 0 {
		detail = "on: " + strings.Join(names, ", ")
	}
	if fixed {
		detail += " — named by CAPSA_PLUGINS"
	}
	return detail
}

// checkExtensions is the `extensions` check: the two the schema needs, with their versions. The bool is false
// when one is missing: the report names the first in their order and ends there, as a start refuses it.
func (r *Report) checkExtensions(facts postgres.Facts) bool {
	var said []string
	for _, name := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		version, installed := facts.Extensions[name]
		if !installed {
			missing := &postgres.ExtensionMissingError{Name: name}
			r.add("extensions", StatusFailed, missing.Error(), "an administrator runs "+missing.Command()+" in this database, once")
			return false
		}
		said = append(said, name+" "+version)
	}
	r.add("extensions", StatusOK, strings.Join(said, "; "), "")
	return true
}

// checkLibrary is the `library` check, asked only when pg_textsearch is installed: the probe that tells whether
// its library is loaded is the extension's own function. The bool is false when it is not loaded.
func (r *Report) checkLibrary(facts postgres.Facts) bool {
	if _, installed := facts.Extensions[postgres.TextSearchExt]; !installed {
		return true
	}
	if facts.Preloaded {
		r.add("library", StatusOK, "pg_textsearch's library is loaded", "")
		return true
	}
	r.add("library", StatusFailed, (&postgres.LibraryNotLoadedError{}).Error(),
		"put "+postgres.PreloadLine+" in the server's configuration and restart the server")
	return false
}

// checkLedger is the `ledger` check, then the ledger brought to the schema this binary carries by the door's own
// way. A ledger a newer capsa wrote, or an applied migration whose file changed, is a failed check and nothing
// is applied. A pending migration is applied, as at every start, and the store answers on the database for the
// checks that read it; nil when the ledger refused.
func (r *Report) checkLedger(ctx context.Context, db *sql.DB) (store.Store, error) {
	schema, err := postgres.Schema()
	if err != nil {
		return nil, fmt.Errorf("the ledger cannot be read against the schema this binary carries: %w", err)
	}
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	state, err := postgres.ReadState(reach, db, schema)
	if err != nil {
		if cutOff(err) {
			return nil, fmt.Errorf("doctor: %w", err)
		}
		if ahead, ok := errors.AsType[*postgres.LedgerAheadError](err); ok {
			r.add("ledger", StatusFailed, ahead.Error(), "run the capsa that made this database, or a newer one")
			return nil, nil
		}
		if changed, ok := errors.AsType[*postgres.MigrationChangedError](err); ok {
			r.add("ledger", StatusFailed, changed.Error(),
				"this database was made by another build of capsa: read its bundles out with that build, drop the database and make it again")
			return nil, nil
		}
		r.add("ledger", StatusFailed, "the ledger could not be read: "+firstLine(doorWord(err).Error()), doctorReachDatabaseFix)
		return nil, nil
	}
	// No width here: the ledger alone. The index of the width is its own check, so a role that may not build
	// it is not read as one that may not carry the schema.
	st, err := toSchema(ctx, db, 0)
	if err != nil {
		if cutOff(err) {
			return nil, fmt.Errorf("doctor: %w", err)
		}
		if failed, ok := errors.AsType[*postgres.MigrationFailedError](err); ok {
			r.add("ledger", StatusFailed, failed.Error(), "a role that may not create in its schema is refused so: read the role check")
			return nil, nil
		}
		r.add("ledger", StatusFailed, "the ledger could not be brought to this binary's schema: "+firstLine(doorWord(err).Error()),
			"read the role check and the server's log")
		return nil, nil
	}
	if len(state.Pending) == 0 {
		r.add("ledger", StatusOK, fmt.Sprintf("at this binary's head: %d migrations applied, none pending", len(state.Applied)), "")
	} else {
		r.add("ledger", StatusOK, fmt.Sprintf("%d of %d migrations applied this run, the rest already in the ledger",
			len(state.Pending), len(state.Applied)+len(state.Pending)), "")
	}
	return st, nil
}

// checkIndex is the `index` check of a database with an embeddings provider: the index of the vector search
// stands at the configured width and in the configured form, built here as at every start — an index of another
// width or of the other form is replaced, since the model or the setting was switched. Without a width nothing is built and nothing is asked. A build that is refused is
// this check's failure, never the ledger's. The error is only for a command that was cut off.
func (r *Report) checkIndex(ctx context.Context, db *sql.DB, width uint, half bool) error {
	if width == 0 {
		return nil
	}
	const op = "index"
	// The store built here wraps the pool the doctor holds and is not closed by the check: the doctor closes
	// the pool once, at its end, and the checks after this one read through it.
	if _, err := toSchemaWith(ctx, db, width, postgres.Options{VectorHalf: half}); err != nil {
		if cutOff(err) {
			return fmt.Errorf("doctor: %w", err)
		}
		r.add(op, StatusFailed, fmt.Sprintf("the index of the vector search could not be built at %d dimensions: %s", width, firstLine(doorWord(err).Error())),
			"read the role check and the server's log")
		return nil
	}
	form := "vector"
	if width > store.FullVectorDim || half {
		form = "halfvec"
	}
	r.add(op, StatusOK, fmt.Sprintf("the index of the vector search stands at %d dimensions over %s", width, form), "")
	return nil
}

// checkSettings is the `role` check and the `storage` check, on what the server says of itself. The role is asked
// of the catalogue: whether it may create in the schema its tables go to. Neither refuses: a start answers a
// role that may not, and a server without fsync keeps every write until it stops.
func (r *Report) checkSettings(ctx context.Context, db *sql.DB) error {
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	s, err := postgres.ReadSettings(reach, db)
	if err != nil {
		if cutOff(err) {
			return fmt.Errorf("doctor: %w", err)
		}
		said := "could not be read: " + firstLine(err.Error())
		r.add("role", StatusWarn, "the role's right in its schema "+said, "")
		r.add("storage", StatusWarn, "the server's fsync "+said, "")
		return nil
	}
	switch {
	case s.MayCreate:
		r.add("role", StatusOK, "the role may create its tables and indexes in schema "+s.Schema, "")
		r.Storage = "database"
	case s.Schema == "":
		r.add("role", StatusWarn, "the role's search path names no schema: its tables cannot be made", "give the role a schema in its search path")
	default:
		r.add("role", StatusWarn, "the role may not create in schema "+s.Schema+": a migration this binary carries cannot be applied",
			"give the role the right (GRANT CREATE ON SCHEMA "+s.Schema+" TO its name), or name the owner's in CAPSA_DATABASE_URL")
	}
	if s.FSync {
		r.add("storage", StatusOK, "fsync is on: a write answered is on the disk", "")
	} else {
		r.add("storage", StatusWarn, "fsync is off on this server: a crash loses the writes it had not made durable",
			"set fsync = on in the server's configuration and restart the server")
	}
	return nil
}

// checkTransportDSN only inspects the configured address: a connection string can carry credentials. A verified
// TLS is the transport of a server that is not loopback; the rest is read as the engine's address was.
func (r *Report) checkTransportDSN(dsn string) {
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() == "" {
		return // the door's validator reports an invalid configuration
	}
	if mode := u.Query().Get("sslmode"); mode == "verify-full" || mode == "verify-ca" {
		r.add("transport", StatusOK, "TLS: the server's certificate is verified (sslmode "+mode+")", "")
		return
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	addr, err := netip.ParseAddr(host)
	if err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() {
			r.add("transport", StatusOK, "a connection to a loopback or private IP address", "")
			return
		}
	} else if !strings.Contains(host, ".") {
		r.add("transport", StatusOK, "a connection to a single-label service name", "")
		return
	}
	r.add("transport", StatusWarn, "a connection neither loopback nor verified TLS to a potentially public PostgreSQL address",
		"set sslmode=verify-full in CAPSA_DATABASE_URL, with the server's certificate signed by a root capsa is given (sslrootcert)")
}

// vectorsOf is the `vectors` check on a store: a warning, never a failure; the old vectors are not ranked
// meanwhile. nil asks nothing.
func (r *Report) vectorsOf(ctx context.Context, st store.Chunks, identity string) {
	if st == nil || identity == "" {
		return
	}
	n, err := st.CountStaleEmbeddings(ctx, "", identity)
	const op = "vectors"
	switch {
	case err != nil:
		r.add(op, StatusWarn, "the stored vectors could not be counted: "+storeCodeOf(err), "")
	case n > 0:
		r.add(op, StatusWarn, fmt.Sprintf("%d chunks carry a vector that is not the configured model's, recipe's or width's, or that was made before the model was recorded: not ranked, or ranked without a record", n),
			"run capsa index: it makes every waiting vector again")
	default:
		r.add(op, StatusOK, "every stored vector is the configured model's, recipe's and width's", "")
	}
}

// storeCodeOf names an error's class and never its text: the server's code, the context's end, or "unknown".
func storeCodeOf(err error) string {
	if refused, ok := errors.AsType[*postgres.Error](err); ok {
		return "SQLSTATE " + refused.SQLState
	}
	if cutOff(err) {
		return "cut off"
	}
	return "unknown"
}

// cutOff says whether the command's own context ended: the report is not made then.
func cutOff(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
