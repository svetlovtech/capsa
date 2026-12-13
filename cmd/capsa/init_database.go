package main

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// envDatabasePerBase is the setting that says a base lives in a database of its own; capsa init reads it for the template alone.
const envDatabasePerBase = "CAPSA_DATABASE_PER_BASE"

// The role and the database capsa init makes on the server an administrator's address names.
const (
	initDatabaseRole = "capsa"
	initDatabaseName = "capsa"
	// initDatabaseMark is capsa init's mark on the role and on the database it made. A role or a database of the
	// name without it is another's, and is never adopted.
	initDatabaseMark = "made by capsa init"
	// initPreloadParameter takes pg_textsearch's library at the server's start, and at no other time.
	initPreloadParameter = "shared_preload_libraries"
	// initPreloadCommandLine is what pg_settings names as the source of a parameter given on the postgres command
	// line: it stands over every configuration file.
	initPreloadCommandLine = "command line"
	// initPackagesDay is the day the two packages' names were read in the repository of PostgreSQL itself.
	initPackagesDay = "2026-12-10"
	// initPasswordIterations is what the server itself uses in a SCRAM-SHA-256 verifier.
	initPasswordIterations = 4096
)

// The server's codes capsa init reads apart.
const (
	// sqlRefusedPassword: the server refused the role's password (28P01).
	sqlRefusedPassword = "28P01"
	// sqlInvalidAuthorization: the server refused the role (28000).
	sqlInvalidAuthorization = "28000"
)

// errInitRestart ends a run that wrote the line: nothing more can be done until the server is started again.
var errInitRestart = errors.New("the server must be started again, and capsa init run again after it")

// initDatabaseOptions is what a caller may choose; the defaults are the constants.
type initDatabaseOptions struct {
	// Role and Database are the names made: capsa and capsa. A test names others, so a server that is not its own
	// is never met on them.
	Role     string
	Database string
}

// initDatabase is what prepareExistingDatabase answers.
type initDatabase struct {
	// View is the document's part of the answer. No address is in it.
	View initDatabaseView
	// URL is the role's address for CAPSA_DATABASE_URL: the env file takes it, and nothing else shows it. It is
	// empty when the role given is not a superuser's and nothing is missing.
	URL string
	// Restart says the server is to be started again before capsa init runs again.
	Restart bool
}

// initDatabaseView is the document's part of `capsa init` on an existing server: names and what was done, never
// an address. The role's password is in it once, at its making.
type initDatabaseView struct {
	// Status is one of: ready — the role given is not a superuser's and nothing is missing; made — the role, the
	// database and the ledger are capsa's from this run; kept — they stood and nothing was made again; restart —
	// the line is written and the server is to be started again; console — the server refused the line and its
	// provider's console takes it; line — the server takes the parameter on its command line.
	Status   string `json:"status"`
	Role     string `json:"role,omitempty"`
	Database string `json:"database,omitempty"`
	// Version is the server's number, as SHOW server_version answers it.
	Version string `json:"version,omitempty"`
	// Password is the role's, shown once when it was made or set again in this run.
	Password string `json:"password,omitempty"`
	// PreloadValue is shared_preload_libraries as this run wants it: the list as it stood and pg_textsearch.
	PreloadValue string `json:"preload_value,omitempty"`
	// Packages names the extensions whose files the server does not carry.
	Packages []string `json:"packages,omitempty"`
	// Grant is the one statement an administrator runs when a role capsa init made stands without the right to make
	// a database — CAPSA_DATABASE_PER_BASE, on by default, needs it. capsa never alters a role that stands.
	Grant string `json:"grant,omitempty"`
	// Template says what the run did to the template database a base's own is made from, with CAPSA_DATABASE_PER_BASE on:
	// made — stood by this run, its database as the role and the two extensions as the superuser; stood — it stood
	// already and is left alone. Empty with the setting off, and for a role that may not make a database: Grant names
	// what an administrator runs.
	Template string `json:"template,omitempty"`
}

// The statuses of the view.
const (
	initDatabaseReady   = "ready"
	initDatabaseMade    = "made"
	initDatabaseKept    = "kept"
	initDatabaseRestart = "restart"
	initDatabaseConsole = "console"
	initDatabaseLine    = "line"
	// What the run did to the template database: made it, or found it standing and left it alone.
	initTemplateMade  = "made"
	initTemplateStood = "stood"
)

// prepareExistingDatabase does, on the server a superuser's address names, what an administrator would do by hand
// for capsa: it writes pg_textsearch's line for the server's next start, makes a role with a generated password and
// a database the role owns, creates the two extensions in it, and brings the database to capsa's schema as the
// role. Each step is said on w before it runs, and each is done only where it is not done: a second run over a
// finished installation changes nothing and keeps the password.
//
// The address given reaches nothing: the answer carries the role's for the env file, and kept — the
// CAPSA_DATABASE_URL of the env file that stands — keeps the role's password when it names the role.
//
// The server is never restarted and never signalled. When the line is to be written the answer says so and the
// error is errInitRestart: the caller keeps what stands, and capsa init is run again after the server's start.
//
// A role that is not a superuser's gets nothing written: the error names what is missing as a start names it, or
// there is none and the view says ready. A role or a database of the name that capsa init did not make, and a
// server without the packages' files, stop the run before anything is written.
func prepareExistingDatabase(ctx context.Context, dsn, kept string, opt initDatabaseOptions, w io.Writer) (initDatabase, error) {
	if opt.Role == "" {
		opt.Role = initDatabaseRole
	}
	if opt.Database == "" {
		opt.Database = initDatabaseName
	}
	for _, name := range []string{opt.Role, opt.Database} {
		if err := initName(name); err != nil {
			return initDatabase{}, err
		}
	}
	admin, err := postgres.Open(dsn)
	if err != nil {
		return initDatabase{}, fmt.Errorf("the database's address %w", err)
	}
	defer func() { _ = admin.Close() }()
	facts, err := readInitServer(ctx, admin, dsn, opt)
	if err != nil {
		return initDatabase{}, initRefusal("read what the server is", err)
	}
	res := initDatabase{View: initDatabaseView{Role: opt.Role, Database: opt.Database, Version: facts.version}}
	if !facts.superuser {
		res.View.Status = initDatabaseReady
		return res, initNotSuperuser(ctx, admin)
	}
	if err := facts.foreign(opt); err != nil {
		return initDatabase{}, err
	}
	if facts.roleOurs && !facts.createdb {
		res.View.Grant = "ALTER ROLE " + opt.Role + " CREATEDB"
	}
	if absent := facts.absent(); len(absent) > 0 {
		res.View.Packages = absent
		return res, &initPackagesError{Extensions: absent, Version: facts.version}
	}
	p := initPreparer{facts: facts, opt: opt, admin: admin, dsn: dsn, w: w}
	if err := p.preload(ctx, &res); err != nil {
		return res, err
	}
	keptPassword := initKeptPassword(kept, dsn, opt.Role)
	password, shown, err := p.role(ctx, keptPassword)
	if err != nil {
		return res, err
	}
	if keptPassword != "" {
		res.URL = kept
	} else {
		res.URL, err = initAddressAs(dsn, opt.Role, password, opt.Database)
		if err != nil {
			return res, err
		}
	}
	if err := p.database(ctx); err != nil {
		return res, err
	}
	if err := p.extensions(ctx); err != nil {
		return res, err
	}
	res.View.Password = ""
	if shown {
		res.View.Password = password
	}
	if res.Restart {
		return res, errInitRestart
	}
	if err := p.ledger(ctx, &res, keptPassword != ""); err != nil {
		return res, err
	}
	if err := p.template(ctx, &res); err != nil {
		return res, err
	}
	if facts.role && facts.database {
		res.View.Status = initDatabaseKept
	} else {
		res.View.Status = initDatabaseMade
	}
	res.View.note(w)
	return res, nil
}

// initServerFacts is what a superuser's connection read about the server before anything was written.
type initServerFacts struct {
	version   string
	superuser bool
	// preload is shared_preload_libraries as it stands.
	preload       []string
	preloadSource string
	// carried says whether the control file of each extension is on the server.
	carried map[string]bool
	// installed is each extension the database holds, with its version; none when the database is not there.
	installed map[string]string
	role      bool
	roleOurs  bool
	// createdb says whether the role may make a database (CREATEDB).
	createdb bool
	database bool
	// databaseOurs says the database carries the mark; its owner is compared apart.
	databaseOurs  bool
	databaseOwner string
}

// readInitServer reads the facts and changes nothing. A role that is not a superuser's is answered with that alone:
// the rest is a superuser's to read.
func readInitServer(ctx context.Context, admin *sql.DB, dsn string, opt initDatabaseOptions) (initServerFacts, error) {
	var f initServerFacts
	err := admin.QueryRowContext(ctx, `SELECT current_setting('server_version'),
		(SELECT rolsuper FROM pg_roles WHERE rolname = current_user)`).Scan(&f.version, &f.superuser)
	if err != nil {
		return f, initRead("the server's version and the role", err)
	}
	if !f.superuser {
		return f, nil
	}
	var preload string
	if err := admin.QueryRowContext(ctx, "SHOW "+initPreloadParameter).Scan(&preload); err != nil {
		return f, initRead("the server's "+initPreloadParameter, err)
	}
	f.preload = initSplitPreload(preload)
	if err := admin.QueryRowContext(ctx, `SELECT source FROM pg_settings WHERE name = $1`, initPreloadParameter).Scan(&f.preloadSource); err != nil {
		return f, initRead("where the server takes "+initPreloadParameter+" from", err)
	}
	f.carried = map[string]bool{}
	var vector, textsearch bool
	err = admin.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = $1),
		EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = $2)`, postgres.VectorExt, postgres.TextSearchExt).Scan(&vector, &textsearch)
	if err != nil {
		return f, initRead("the extensions the server carries", err)
	}
	f.carried[postgres.VectorExt], f.carried[postgres.TextSearchExt] = vector, textsearch
	if err := f.readNames(ctx, admin, opt); err != nil {
		return f, err
	}
	if !f.database {
		return f, nil
	}
	address, err := initAddressAs(dsn, "", "", opt.Database)
	if err != nil {
		return f, err
	}
	target, err := postgres.Open(address)
	if err != nil {
		return f, fmt.Errorf("the database %s: %w", opt.Database, err)
	}
	defer func() { _ = target.Close() }()
	inspected, err := postgres.Inspect(ctx, target)
	if err != nil {
		return f, initRead("the extensions the database "+opt.Database+" holds", err)
	}
	f.installed = inspected.Extensions
	return f, nil
}

// readNames reads the role of the name and the database of the name: whether each is there, and whether it is capsa
// init's.
func (f *initServerFacts) readNames(ctx context.Context, admin *sql.DB, opt initDatabaseOptions) error {
	marked := false
	err := admin.QueryRowContext(ctx, `SELECT COALESCE(shobj_description(oid, 'pg_authid'), '') = $2, rolcreatedb FROM pg_roles WHERE rolname = $1`,
		opt.Role, initDatabaseMark).Scan(&marked, &f.createdb)
	switch {
	case err == nil:
		f.role, f.roleOurs = true, marked
	case !errors.Is(err, sql.ErrNoRows):
		return initRead("the role "+opt.Role, err)
	}
	// A database's comment is a shared object's: shobj_description reads it from any database of the cluster;
	// obj_description reads the per-database catalogue and answers nothing here.
	owner := ""
	err = admin.QueryRowContext(ctx, `SELECT pg_get_userbyid(datdba), COALESCE(shobj_description(oid, 'pg_database'), '') = $2 FROM pg_database WHERE datname = $1`,
		opt.Database, initDatabaseMark).Scan(&owner, &marked)
	switch {
	case err == nil:
		f.database, f.databaseOurs, f.databaseOwner = true, marked, owner
	case !errors.Is(err, sql.ErrNoRows):
		return initRead("the database "+opt.Database, err)
	}
	return nil
}

// preloaded says the server loads pg_textsearch's library: the list as it stands names it.
func (f *initServerFacts) preloaded() bool {
	return slices.ContainsFunc(f.preload, func(lib string) bool {
		return lib == postgres.TextSearchExt || strings.HasSuffix(lib, "/"+postgres.TextSearchExt)
	})
}

// foreign names a role or a database of the name that capsa init did not make: the run stops before anything is
// written.
func (f *initServerFacts) foreign(opt initDatabaseOptions) error {
	var refused []error
	if f.role && !f.roleOurs {
		refused = append(refused, fmt.Errorf("the role %s is on this server and capsa init did not make it: it is not adopted — "+
			"give capsa init the address of a role that may use this database instead, or drop the role yourself and run capsa init again", opt.Role))
	}
	switch {
	case f.database && !f.databaseOurs:
		refused = append(refused, fmt.Errorf("the database %s is on this server and capsa init did not make it: it is not adopted — "+
			"give capsa init the address of a role that may use this database instead, or drop the database yourself and run capsa init again", opt.Database))
	case f.database && f.databaseOwner != opt.Role:
		refused = append(refused, fmt.Errorf("the database %s was made by capsa init but its owner is %s, not the role %s: capsa init adopts neither",
			opt.Database, f.databaseOwner, opt.Role))
	}
	return errors.Join(refused...)
}

// absent names the extensions that the database lacks and the server carries no files of: no SQL can install them.
func (f *initServerFacts) absent() []string {
	var names []string
	for _, name := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		if _, installed := f.installed[name]; !installed && !f.carried[name] {
			names = append(names, name)
		}
	}
	return names
}

// initPackages names the two packages in the repository of PostgreSQL itself for the server's major number.
func initPackages(version string) []string {
	major, _, _ := strings.Cut(version, ".")
	return []string{"postgresql-" + major + "-pgvector", "postgresql-" + major + "-pg-textsearch"}
}

// initPreparer is one run's writes, each said before it is sent.
type initPreparer struct {
	facts initServerFacts
	opt   initDatabaseOptions
	admin *sql.DB
	dsn   string
	w     io.Writer
}

func (p *initPreparer) say(step string) {
	_, _ = fmt.Fprintf(p.w, "database: %s\n", step)
}

// preload writes pg_textsearch's line when the library is not loaded, and names the server's next start: a list,
// every name an identifier of its own, for the server reads a list in one string literal as one name. A server
// that takes the parameter on its command line is not written to: the command line stands over the file. One that
// refuses the line is a provider's console's to set.
func (p *initPreparer) preload(ctx context.Context, res *initDatabase) error {
	if p.facts.preloaded() {
		return nil
	}
	res.Restart = true
	list := initPreloadList(p.facts.preload)
	res.View.PreloadValue = initPreloadValue(list)
	if p.facts.preloadSource == initPreloadCommandLine {
		res.View.Status = initDatabaseLine
		return nil
	}
	p.say("writing " + initPreloadParameter + " for the server's next start: " + res.View.PreloadValue)
	err := initExec(ctx, p.admin, "write "+initPreloadParameter, initPreloadStatement(list))
	switch _, refused := initRefusedCode(err); {
	case err == nil:
		res.View.Status = initDatabaseRestart
	case refused:
		res.View.Status = initDatabaseConsole
	default:
		return err
	}
	return nil
}

// role makes the role, or sets its password again when no address of this home holds one, or keeps it. The password
// is shown when it is new.
func (p *initPreparer) role(ctx context.Context, keptPassword string) (password string, shown bool, err error) {
	if keptPassword != "" && p.facts.role {
		p.say("the role " + p.opt.Role + " stands; its password is kept")
		return keptPassword, false, nil
	}
	password, shown, err = initRolePassword(keptPassword)
	if err != nil {
		return "", false, err
	}
	if !p.facts.role {
		p.say("making the role " + p.opt.Role)
		if err := p.makeRole(ctx, password); err != nil {
			return "", false, err
		}
		return password, shown, nil
	}
	p.say("setting the password of the role " + p.opt.Role + " again: no env file of this home holds it")
	return password, shown, p.setPassword(ctx, password)
}

// initRolePassword is the password of a role to make: the one the env file holds, or one made and shown.
func initRolePassword(keptPassword string) (password string, shown bool, err error) {
	if keptPassword != "" {
		return keptPassword, false, nil
	}
	if password, err = initGeneratePassword(); err != nil {
		return "", false, err
	}
	return password, true, nil
}

// makeRole makes the role: it may log in, and may make a database — a base lives in one of its own by default — and
// does nothing a superuser or a maker of roles does. The mark says it is capsa init's. A role that stands is made
// by nothing here: capsa never widens a right an administrator may have withheld, and the view names the grant.
func (p *initPreparer) makeRole(ctx context.Context, password string) error {
	stored, err := initStoredPassword(password)
	if err != nil {
		return err
	}
	if err := initExec(ctx, p.admin, "make the role "+p.opt.Role, `CREATE ROLE "`+p.opt.Role+`" LOGIN NOSUPERUSER CREATEDB NOCREATEROLE NOREPLICATION PASSWORD '`+stored+`'`); err != nil {
		return err
	}
	return initExec(ctx, p.admin, "mark the role "+p.opt.Role, `COMMENT ON ROLE "`+p.opt.Role+`" IS '`+initDatabaseMark+`'`)
}

// database makes the database, owned by the role, and marks it.
func (p *initPreparer) database(ctx context.Context) error {
	if p.facts.database {
		p.say("the database " + p.opt.Database + " stands")
		return nil
	}
	p.say("making the database " + p.opt.Database + ", owned by the role " + p.opt.Role)
	if err := initExec(ctx, p.admin, "make the database "+p.opt.Database, `CREATE DATABASE "`+p.opt.Database+`" OWNER "`+p.opt.Role+`"`); err != nil {
		return err
	}
	return initExec(ctx, p.admin, "mark the database "+p.opt.Database, `COMMENT ON DATABASE "`+p.opt.Database+`" IS '`+initDatabaseMark+`'`)
}

// extensions creates in the database each extension it lacks, as the superuser given. pg_textsearch waits for the
// server's start when the library is not loaded: the server refuses it until then. Each becomes the role's where
// the server allows it; where it does not, the superuser stays its owner.
func (p *initPreparer) extensions(ctx context.Context) error {
	target, err := initAddressAs(p.dsn, "", "", p.opt.Database)
	if err != nil {
		return err
	}
	targetDB, err := postgres.Open(target)
	if err != nil {
		return fmt.Errorf("the database's address %w", err)
	}
	defer func() { _ = targetDB.Close() }()
	for _, name := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		// pg_textsearch waits for the server's start when the library is not loaded: the server refuses it until then.
		if _, installed := p.facts.installed[name]; installed || name == postgres.TextSearchExt && !p.facts.preloaded() {
			continue
		}
		p.say("creating the extension " + name + " in the database " + p.opt.Database)
		if err := initExec(ctx, targetDB, "create the extension "+name, "CREATE EXTENSION IF NOT EXISTS "+name); err != nil {
			return err
		}
	}
	return p.owners(ctx, targetDB)
}

// owners gives each extension to the role where the server allows it.
func (p *initPreparer) owners(ctx context.Context, target *sql.DB) error {
	rows, err := target.QueryContext(ctx, `SELECT extname, pg_get_userbyid(extowner) FROM pg_extension WHERE extname IN ($1, $2)`,
		postgres.VectorExt, postgres.TextSearchExt)
	if err != nil {
		return initRefusal("read the extensions' owners", err)
	}
	defer func() { _ = rows.Close() }()
	var held [][2]string
	for rows.Next() {
		var name, owner string
		if err := rows.Scan(&name, &owner); err != nil {
			return initRefusal("read the extensions' owners", err)
		}
		held = append(held, [2]string{name, owner})
	}
	if err := rows.Err(); err != nil {
		return initRefusal("read the extensions' owners", err)
	}
	for _, e := range held {
		if e[1] == p.opt.Role {
			continue
		}
		p.say("the extension " + e[0] + " becomes the role " + p.opt.Role + "'s")
		err := initExec(ctx, target, "give the extension "+e[0]+" to the role", `ALTER EXTENSION "`+e[0]+`" OWNER TO "`+p.opt.Role+`"`)
		if _, refused := initRefusedCode(err); refused {
			p.say("the server keeps the extension " + e[0] + " owned by " + e[1])
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// template stands, with the setting on, the template database a base's own is made from — the fourth fact of the
// document beside the database, the role and the extensions — as a start and the making of a base stand it: the one
// standing, on the role's own store, with the superuser's address for the two extensions, which a role that may make a
// database is refused where neither is trusted. The database is made as the role, which owns it then and copies it when
// a base is made. A template that stands is left alone — never re-owned, never altered. A role that may not make a
// database is named with the grant and the three statements, and nothing is asked of the template. The setting is read
// as a process reads it, on by default: the env file is read by the commands after the init.
func (p *initPreparer) template(ctx context.Context, res *initDatabase) error {
	if strings.TrimSpace(os.Getenv(envDatabasePerBase)) == "off" || res.View.Grant != "" {
		return nil
	}
	var stands bool
	if err := p.admin.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, store.TemplateDatabase).Scan(&stands); err != nil {
		return initRead("the template "+store.TemplateDatabase, err)
	}
	if stands {
		p.say("the template " + store.TemplateDatabase + " stands")
		res.View.Template = initTemplateStood
		return nil
	}
	p.say("standing the template " + store.TemplateDatabase + ": its database as the role " + p.opt.Role + ", which owns it; the two extensions as the superuser")
	cfg := &capsa.Config{DatabaseURL: res.URL, DatabasePerBase: true}
	home, _, _, err := cfg.NewStore(ctx)
	if err != nil {
		return fmt.Errorf("the home, as the role, to stand the template: %w", err)
	}
	defer func() { _ = home.Close() }()
	if err := cfg.StandTemplate(ctx, home, p.dsn); err != nil {
		return fmt.Errorf("stand the template %s: %w", store.TemplateDatabase, err)
	}
	res.View.Template = initTemplateMade
	return nil
}

// ledger opens the database as the role, asks of it what a start asks, and brings it to capsa's schema. A password
// the env file holds that the server refuses is replaced: a new one is made and shown once.
func (p *initPreparer) ledger(ctx context.Context, res *initDatabase, fromFile bool) error {
	err := p.apply(ctx, res.URL)
	if err == nil || !initRefusedRole(err) || !fromFile {
		return initRoleWord(p.opt.Role, err)
	}
	p.say("the password the env file holds is refused for the role " + p.opt.Role + ": making another")
	password, err := initGeneratePassword()
	if err != nil {
		return err
	}
	if err := p.setPassword(ctx, password); err != nil {
		return err
	}
	res.URL, err = initAddressAs(p.dsn, p.opt.Role, password, p.opt.Database)
	res.View.Password = password
	if err != nil {
		return err
	}
	return initRoleWord(p.opt.Role, p.apply(ctx, res.URL))
}

// apply is what a start does as the role: Require, then the ledger.
func (p *initPreparer) apply(ctx context.Context, address string) error {
	role, err := postgres.Open(address)
	if err != nil {
		return fmt.Errorf("the role's address %w", err)
	}
	defer func() { _ = role.Close() }()
	if err := postgres.Require(ctx, role); err != nil {
		return fmt.Errorf("as the role: %w", err)
	}
	st, err := postgres.New(ctx, role)
	if st != nil {
		_ = st.Close()
	}
	if err != nil {
		return fmt.Errorf("the ledger, as the role: %w", err)
	}
	return nil
}

// setPassword sets the role's password again.
func (p *initPreparer) setPassword(ctx context.Context, password string) error {
	stored, err := initStoredPassword(password)
	if err != nil {
		return err
	}
	return initExec(ctx, p.admin, "set the password of the role "+p.opt.Role, `ALTER ROLE "`+p.opt.Role+`" WITH PASSWORD '`+stored+`'`)
}

// note says on w what a person does next: to start the server again, or to grant a role that stands the right a
// base's database needs. The view's status and its grant say whether anything is.
func (v *initDatabaseView) note(w io.Writer) {
	if v.Grant != "" {
		_, _ = fmt.Fprintf(w, "database: the role %s may not make a database, which a base of its own needs (CAPSA_DATABASE_PER_BASE, on by default); an administrator runs: %s, then capsa init again with the same address — with the setting on it stands the template %s; by hand: %s (%s)\n",
			v.Role, v.Grant, store.TemplateDatabase, store.TemplateStatements, store.TemplateOwnership)
	}
	switch v.Status {
	case initDatabaseRestart:
		_, _ = fmt.Fprintf(w, "database: restart the PostgreSQL server (`systemctl restart postgresql` on a systemd server; a managed instance: "+
			"its console) — it loads pg_textsearch at its start alone — then run capsa init again with the same address\n")
	case initDatabaseConsole:
		_, _ = fmt.Fprintf(w, "database: the server refused %s: set %s = '%s' from its provider's console, restart the server, "+
			"then run capsa init again with the same address\n", initPreloadParameter, initPreloadParameter, v.PreloadValue)
	case initDatabaseLine:
		_, _ = fmt.Fprintf(w, "database: the server takes %s on its command line, which stands over its configuration files: "+
			"put '%s' there, start the server again, then run capsa init again with the same address\n", initPreloadParameter, v.PreloadValue)
	}
}

// initNotSuperuser is the answer to an address whose role is not a superuser's: nothing is written, and what the
// database lacks is named as a start names it. A database that lacks nothing is ready: the address is capsa's own.
func initNotSuperuser(ctx context.Context, db *sql.DB) error {
	facts, err := postgres.Inspect(ctx, db)
	if err != nil {
		return fmt.Errorf("the database could not be read: %w", err)
	}
	var missing []error
	for _, name := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		if _, installed := facts.Extensions[name]; !installed {
			missing = append(missing, &postgres.ExtensionMissingError{Name: name})
		}
	}
	// A server that was started without the library is named as the third thing: the line is a start's to have,
	// and an administrator reads all three together. When the extension is not installed Inspect answers
	// Preloaded false, as a probe needs the extension.
	if !facts.Preloaded {
		missing = append(missing, &postgres.LibraryNotLoadedError{})
	}
	if len(missing) == 0 {
		return nil
	}
	return &initNotSuperuserError{Missing: missing}
}

// initNotSuperuserError: the address names a role that is not a superuser's, and what only a superuser does once is
// missing. Each is named as a start names it.
type initNotSuperuserError struct{ Missing []error }

func (e *initNotSuperuserError) Error() string {
	lines := make([]string, 0, 1+len(e.Missing))
	lines = append(lines, "the address names a role that is not a superuser's, so capsa writes nothing on this server: "+
		"an administrator does what is missing once, or gives capsa init a superuser's address")
	for _, m := range e.Missing {
		lines = append(lines, m.Error())
	}
	return strings.Join(lines, "\n")
}

func (e *initNotSuperuserError) Unwrap() []error { return e.Missing }

// initPackagesError: the server carries no files of an extension capsa needs, and no SQL can put them there.
type initPackagesError struct {
	Extensions []string
	Version    string
}

func (e *initPackagesError) Error() string {
	return "the server carries no files of " + strings.Join(e.Extensions, " and ") + ", and no SQL can put them there: capsa wrote nothing. " +
		"An administrator of this system installs " + strings.Join(initPackages(e.Version), " and ") +
		" — the names in the repository of PostgreSQL itself (apt.postgresql.org), read on " + initPackagesDay +
		" — or a build; a managed instance: the provider's own way. Then capsa init is run again"
}

// initDatabaseError: the server refused a statement capsa init sent, or did not answer. The step and the code alone
// travel: the server's message can quote a statement, and a statement here can carry a password's form.
type initDatabaseError struct {
	Step string
	Code string
}

func (e *initDatabaseError) Error() string {
	if e.Code == "" {
		return "the server did not answer while capsa tried to " + e.Step
	}
	return "the server refused to " + e.Step + " and answered SQLSTATE " + e.Code
}

// initRefusal makes a statement's error capsa's own: nil stays nil, an interrupt stays the context's, and the
// server's answer keeps its code alone.
func initRefusal(step string, err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	refused := &initDatabaseError{Step: step}
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok {
		refused.Code = pe.Code
	}
	return refused
}

// initExec sends a statement and answers the server's refusal by its code alone.
func initExec(ctx context.Context, db *sql.DB, step, statement string) error {
	_, err := db.ExecContext(ctx, statement)
	return initRefusal(step, err)
}

// initRead wraps a failed read in what was read. A server's message never travels further: the caller keeps the
// code alone, and a store error is capsa's own.
func initRead(what string, err error) error {
	return fmt.Errorf("read %s: %w", what, err)
}

// initRefusedCode is the code the server answered to a statement: true when it refused, whatever the code.
func initRefusedCode(err error) (string, bool) {
	if refused, ok := errors.AsType[*initDatabaseError](err); ok {
		return refused.Code, refused.Code != ""
	}
	return "", false
}

// initRefusedRole says the server refused the role or its password, as the store on PostgreSQL says it.
func initRefusedRole(err error) bool {
	refused, ok := errors.AsType[*postgres.Error](err)
	return ok && (refused.SQLState == sqlRefusedPassword || refused.SQLState == sqlInvalidAuthorization)
}

// initRoleWord names a refusal of the role in a person's words; the store's other errors stand as they are.
func initRoleWord(role string, err error) error {
	if err == nil || !initRefusedRole(err) {
		return err
	}
	return fmt.Errorf("the server refused the role %s or its password: %w", role, err)
}

// initStoredPassword is a role's password in the SCRAM-SHA-256 form, always. The server stores a verifier that is
// already in that form as it is, whatever its password_encryption, and a role holding one authenticates by SCRAM
// under an md5 line of pg_hba.conf too (measured on the database's image, 2026-12-11): no md5 verifier is made.
// The statement carries no plaintext: the log and the statistics of a server keep the text of a statement.
func initStoredPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("make the role's password: %w", err)
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, initPasswordIterations, sha256.Size)
	if err != nil {
		return "", fmt.Errorf("make the role's password: %w", err)
	}
	stored := sha256.Sum256(initHMAC(salted, []byte("Client Key")))
	server := initHMAC(salted, []byte("Server Key"))
	return "SCRAM-SHA-256$" + strconv.Itoa(initPasswordIterations) + ":" + base64.StdEncoding.EncodeToString(salt) + "$" +
		base64.StdEncoding.EncodeToString(stored[:]) + ":" + base64.StdEncoding.EncodeToString(server), nil
}

func initHMAC(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(data)
	return m.Sum(nil)
}

// initKeptPassword is the password in the address the home's env file holds, when that address names the role on
// this server: the password is kept then.
func initKeptPassword(kept, dsn, role string) string {
	k, err := url.Parse(kept)
	if err != nil || k.User == nil || k.User.Username() != role {
		return ""
	}
	d, err := url.Parse(dsn)
	if err != nil || !strings.EqualFold(k.Host, d.Host) {
		return ""
	}
	password, set := k.User.Password()
	if !set || password == "" {
		return ""
	}
	return password
}

// initAddressAs is an address with another role, another password and another database; the rest of it stands as it
// was given. Nothing is echoed of it: one carries a password.
func initAddressAs(dsn, role, password, database string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", postgres.ErrNotURL
	}
	if database != "" {
		u.Path, u.RawPath = "/"+database, ""
	}
	switch {
	case role == "":
	case password == "":
		u.User = url.User(role)
	default:
		u.User = url.UserPassword(role, password)
	}
	return u.String(), nil
}

// initPreloadList is the line the run writes: the names as the server answered them, and pg_textsearch last.
// It is asked when the standing list names no pg_textsearch, so the list carries it once.
func initPreloadList(standing []string) []string {
	return append(slices.Clone(standing), postgres.TextSearchExt)
}

// initPreloadStatement is the statement that writes the list to the server's configuration: every name an
// identifier of its own, a quote of the name's doubled inside. The server takes a list in one string literal as
// ONE name, whatever commas are in it, and its next start fails on it.
func initPreloadStatement(list []string) string {
	names := make([]string, len(list))
	for i, name := range list {
		names[i] = `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return "ALTER SYSTEM SET " + initPreloadParameter + " = " + strings.Join(names, ", ")
}

// initPreloadValue is the list as a configuration file and a command line read it: names apart by commas, and one
// that holds a comma, a quote or whitespace in double quotes, a quote of its own doubled inside.
func initPreloadValue(list []string) string {
	values := make([]string, len(list))
	for i, name := range list {
		values[i] = name
		if initPreloadNeedsQuotes(name) {
			values[i] = `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		}
	}
	return strings.Join(values, ", ")
}

// initPreloadSpace is the whitespace the server reads around a name: the C locale's.
const initPreloadSpace = " \t\n\r\v\f"

// initPreloadNeedsQuotes says whether the server reads a name as one inside double quotes alone: it holds a
// comma, a quote or whitespace.
func initPreloadNeedsQuotes(name string) bool {
	return strings.ContainsAny(name, `,"`) || strings.ContainsAny(name, initPreloadSpace)
}

// initSplitPreload is shared_preload_libraries as the server answers it: names apart by commas, whitespace around
// a name not a name's, and a name in double quotes one name to its closing quote, a quote of its own doubled
// inside — such a name holds a comma or whitespace.
func initSplitPreload(value string) []string {
	var list []string
	for rest := strings.Trim(value, initPreloadSpace); rest != ""; rest = strings.TrimLeft(rest, initPreloadSpace+",") {
		var name string
		if rest[0] == '"' {
			body := rest[1:]
			end := len(body)
			for i := 0; i < len(body); i++ {
				if body[i] != '"' {
					continue
				}
				if strings.HasPrefix(body[i:], `""`) {
					i++
					continue
				}
				end = i
				break
			}
			name = strings.ReplaceAll(body[:end], `""`, `"`)
			rest = body[min(end+1, len(body)):]
		} else {
			i := strings.IndexAny(rest, ","+initPreloadSpace)
			if i < 0 {
				i = len(rest)
			}
			name, rest = rest[:i], rest[i:]
		}
		if name != "" {
			list = append(list, name)
		}
	}
	return list
}

// initName refuses a name capsa cannot quote into a statement as it is. The names are the binary's own; a test
// gives others, and they meet the same rule.
func initName(name string) error {
	if name == "" || len(name) > 63 {
		return fmt.Errorf("%d bytes is not a length capsa may give a role or a database: 1 to 63", len(name))
	}
	for i, r := range name {
		letter, digit := r >= 'a' && r <= 'z' || r == '_', r >= '0' && r <= '9'
		switch {
		case letter:
		case digit && i > 0:
		default:
			return errors.New("a role's and a database's name is 1 to 63 bytes of small letters, digits and '_', a letter first")
		}
	}
	return nil
}
