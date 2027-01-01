// The constructors of the composition root: the reranker, the embeddings provider, the logger, the
// store and the service that a server or the CLI is built from, and under them the door of a
// database - its template, its ledger and the word of a refusal. The settings and their validation
// are config.go's.

package capsa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/ext/tasks"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
	"github.com/svetlovtech/capsa/internal/source/gdrive"
	"github.com/svetlovtech/capsa/internal/source/yandex"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/usage"
	"github.com/svetlovtech/capsa/sdk"
)

// reporter is what the provider clients report their calls to: the process's meter, nobody without one.
func (c *Config) reporter() usage.Reporter {
	if c.Meter == nil {
		return nil
	}
	return c.Meter
}

// NewReranker builds the reranker of the configuration; nil (and no error) when no endpoint is set.
func (c *Config) newReranker() (rerank.Provider, error) {
	p, err := rerank.New(&rerank.Config{BaseURL: c.RerankBaseURL, APIKey: c.RerankAPIKey, Model: c.RerankModel, API: rerank.API(c.RerankAPI), Timeout: c.RerankTimeout, Report: c.reporter()})
	if err != nil {
		return nil, fmt.Errorf("CAPSA_RERANK_BASE_URL: %w", err)
	}
	return p, nil
}

// reachTimeout is how long the door waits for the database to answer at a start, and how long a cleanup that outlives
// its caller's context — the drop of a template made half-way — may take.
const reachTimeout = 30 * time.Second

// startTimeout is how long the door waits for the database to come to the schema this binary carries: the
// ledger, and the index of the vector search at the provider's width. A start that ran out ends with that word;
// the next one goes on from what was committed.
const startTimeout = 2 * time.Minute

// NewStore is how every process reaches the home database. It opens the one CAPSA_DATABASE_URL names, asks of it
// what a start needs — the two extensions and pg_textsearch's library, which capsa verifies and never installs —
// brings it to the schema this binary carries (the ledger) and the index of the vector search at the configured
// width, and answers the store on it, as a store.Store. Beside the store it answers what the start already read
// of the database (the facts) and how its ledger is read live (ReadLedger), for the status view; a caller that
// needs neither drops both. The caller closes the store at its end. What is missing is capsa's own error under
// the setting's name, and no error carries the address: the server's message is left at the store, and its code
// alone stands in its place.
func (c *Config) NewStore(ctx context.Context) (store.Store, postgres.Facts, ReadLedger, error) {
	return c.openDatabase(ctx, c.DatabaseURL, envDatabaseURL)
}

// openDatabase is the sequence every database of an installation runs at its open — reach, the ledger, the index
// of the vector search at the configured width — on the database a connection string names: the home, which
// NewStore opens, and the template a base is made from and a base's own. named is how an error names the database
// — the setting's name for the home, a database's name for another — and never the address.
func (c *Config) openDatabase(ctx context.Context, dsn, named string) (store.Store, postgres.Facts, ReadLedger, error) {
	// The pool's reader of the server's notices logs to the configured logger, as the process does.
	db, err := postgres.OpenWithNotices(dsn, c.NewLogger())
	if err != nil {
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s %w", named, err)
	}
	// A Config built by hand may carry a unit in any case: the build is given the server's spelling.
	buildMem, _ := indexBuildMem(c.IndexBuildMem)
	// BM25's pair is named where the configuration read it: a Config built by hand carries neither — both zero, which no
	// configuration takes — and the word indexes then stand as they are.
	var k1, b *float64
	if c.FTSK1 != 0 || c.FTSB != 0 {
		k1, b = &c.FTSK1, &c.FTSB
	}
	st, facts, err := openStore(ctx, db, c.VectorWidth(), postgres.Options{IndexBuildMem: buildMem, VectorHalf: c.VectorHalf,
		WordK1: k1, WordB: b})
	if err != nil {
		_ = db.Close()
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s: %w", named, doorWord(err))
	}
	// The normalisation is read by a write and by a search alike: set here, before the first statement.
	st.SetNormalisedWords(c.FTSNorm)
	// The bound of a blob's write is asked of the size before a byte is written: set here, before the first write.
	st.SetFileMax(c.fileMaxBytes())
	// The file store of the installation — the place of a blob's bytes and of an asset's, one store — is set here
	// too: every database of the installation reads and writes a blob through the one its settings name.
	if err := c.setFileStore(st); err != nil {
		_ = st.Close()
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s: %w", named, err)
	}
	schema, err := postgres.Schema()
	if err != nil {
		_ = st.Close()
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s: %w", named, err)
	}
	// The ledger read live on the pool the store serves from: what the next start would apply.
	read := func(ctx context.Context) ([]int, []int, error) {
		state, err := postgres.ReadState(ctx, db, schema)
		if err != nil {
			return nil, nil, err //nolint:wrapcheck // the store's own error: the code alone, and the ledger's words name what it read
		}
		return state.Applied, state.Pending, nil
	}
	return st, facts, read, nil
}

// errTemplateRefused: the role capsa serves as may not make the template database.
var errTemplateRefused = errors.New("the role may not make a database")

// EnsureTemplate stands the template database — the one a base's own is made from — at the head of the migrations when
// a base may live in a database of its own (CAPSA_DATABASE_PER_BASE); with the setting off nothing is asked. Missing, it is
// made from template0 with both extensions, by the role capsa serves as when that role may — one that may not, a role capsa
// init made before it gave CREATEDB or one an administrator withheld the right from, leaves it missing, and the making of a
// base is refused then with store.TemplateStatements. A command of the CLI that makes a base stands the template first
// through the door NewService gives the service (templateDoor), the same work on the store it serves from. Whatever stands
// is opened once, as every database of an installation is, and closed at once: the server refuses a copy from a template
// another session holds. Nothing here fails a start: what could not be done is one line with no address, and a template
// made half-way is dropped.
func (c *Config) EnsureTemplate(ctx context.Context, home store.Databases, logger *slog.Logger) {
	if !c.DatabasePerBase {
		return
	}
	if err := c.StandTemplate(ctx, home, ""); err != nil {
		logger.Warn("capsa: the template database stands not at the head of the migrations; a base is refused its making until it does",
			"template", store.TemplateDatabase, "error", err)
	}
}

// StandTemplate is the one standing of the template for the three that stand it — a start (EnsureTemplate), the making
// of a base (templateDoor) and capsa init — and EnsureTemplate's work: its error says what stood in the way and never an
// address. admin is the address of a superuser, given by capsa init alone and empty elsewhere: a template made here takes
// its two extensions there, for a role that may make a database is refused them where neither is trusted; with nothing
// given they are the role's, as they are in every database of an installation.
func (c *Config) StandTemplate(ctx context.Context, home store.Databases, admin string) error {
	stands, err := home.HasDatabase(ctx, store.TemplateDatabase)
	if err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	if !stands {
		if err := c.makeTemplate(ctx, home, admin); err != nil {
			return err
		}
	}
	dsn, err := postgres.InDatabase(c.DatabaseURL, store.TemplateDatabase)
	if err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	st, _, _, err := c.openDatabase(ctx, dsn, store.TemplateDatabase)
	if err != nil {
		return err
	}
	if err := st.Close(); err != nil {
		return fmt.Errorf("close the template %s: %w", store.TemplateDatabase, err)
	}
	return nil
}

// The door's waits: how many times it reads the template again when another process is making it, and the pause
// between two reads. A template its maker has not finished in them is the error, with the cause.
const (
	templateWaits = 20
	templateWait  = 100 * time.Millisecond
)

// templateDoor is the door of the template's standing that NewService gives the service: a making of a base that finds
// the template missing stands it as a start does — StandTemplate, on the store the service serves from. With the
// setting off it is nil, and nothing asks for a template. A second process that finds the template made meanwhile —
// another making's, a start's — goes on: after an error the name is read again, and a template that stands is stood
// once more, which opens it and brings it to the head; one its maker has not finished is waited for, briefly. A
// template that does not stand after an error is the refusal as it is: the role may not make it. The error says what
// stood in the way and never an address.
func (c *Config) templateDoor(home store.Databases) func(context.Context) error {
	if !c.DatabasePerBase {
		return nil
	}
	return func(ctx context.Context) error {
		err := c.StandTemplate(ctx, home, "")
		for waits := 0; err != nil && waits < templateWaits; waits++ {
			stands, askErr := home.HasDatabase(ctx, store.TemplateDatabase)
			if askErr != nil || !stands {
				return err
			}
			if waits > 0 {
				select {
				case <-ctx.Done():
					return errors.Join(err, ctx.Err())
				case <-time.After(templateWait):
				}
			}
			err = c.StandTemplate(ctx, home, "")
		}
		return err
	}
}

// makeTemplate makes the template from template0, as the role, which owns it then and copies it when a base is made, and
// with both extensions: at admin's address when a superuser's is given, else the role's. What was made when the extensions
// failed is dropped, best-effort, and both are named. The drop is a cleanup that must outlive the caller's context: a
// context that was cut is what cut the extensions short — a start's end, a request's end — and on it the drop would fail
// too, and a template made half-way and left standing is refused at every later start, for the extension it lacks. The
// drop has a time of its own.
func (c *Config) makeTemplate(ctx context.Context, home store.Databases, admin string) error {
	role, may, err := home.CreateDatabaseRight(ctx)
	if err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	if !may {
		return fmt.Errorf("%w (%s); an administrator runs ALTER ROLE %s CREATEDB, then %s — %s", errTemplateRefused, role, role, store.TemplateStatements, store.TemplateOwnership)
	}
	if err := home.CreateDatabase(ctx, store.TemplateDatabase, "template0"); err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	at := c.DatabaseURL
	if admin != "" {
		at = admin
	}
	dsn, err := postgres.InDatabase(at, store.TemplateDatabase)
	if err == nil {
		err = postgres.CreateExtensions(ctx, dsn)
	}
	if err == nil {
		return nil
	}
	what := fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	drop, cancel := context.WithTimeout(context.WithoutCancel(ctx), reachTimeout)
	defer cancel()
	if dropErr := home.DropDatabase(drop, store.TemplateDatabase); dropErr != nil {
		return errors.Join(what, fmt.Errorf("its drop after that: %w", dropErr))
	}
	return what
}

// ReadLedger reads the schema ledger of the database the door opened: the versions applied, and the ones this
// binary applies at its next start. The status view asks it live; a start reads it once itself.
type ReadLedger func(ctx context.Context) (applied, pending []int, err error)

// openStore is NewStore on an open database: what a start asks of it, then the ledger and the index of the
// vector search at the width given — none built with no width, as without an embeddings provider.
func openStore(ctx context.Context, db *sql.DB, width uint, opts postgres.Options) (store.Store, postgres.Facts, error) {
	facts, err := reachDatabase(ctx, db)
	if err != nil {
		return nil, postgres.Facts{}, err
	}
	st, err := toSchemaWith(ctx, db, width, opts)
	if err != nil {
		return nil, postgres.Facts{}, err
	}
	return st, facts, nil
}

// setFileStore gives a store the installation's file store — nil when the settings name none, and the store then
// keeps a blob's bytes in the column.
func (c *Config) setFileStore(st store.Store) error {
	fs, err := c.OpenFileStore()
	if err != nil {
		return err
	}
	if files, ok := st.(store.Files); ok {
		files.SetFileStore(fs)
	}
	return nil
}

// reachDatabase asks of the database what a start needs, each question in its own time: a server that stops
// answering ends a start instead of holding it. The facts it read are the start's answer too: a second read
// would ask the same of the server again.
func reachDatabase(ctx context.Context, db *sql.DB) (postgres.Facts, error) {
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	facts, err := postgres.Inspect(reach, db)
	if err != nil {
		return postgres.Facts{}, err //nolint:wrapcheck // capsa's own error; NewStore words it under the setting's name
	}
	if err := facts.Require(); err != nil {
		return postgres.Facts{}, err //nolint:wrapcheck // as Inspect's
	}
	return facts, nil
}

// toSchema brings the database to the schema this binary carries and builds the index of the vector search at
// the width given, under one bound: a statement left half-way by its end is taken back with its transaction.
func toSchema(ctx context.Context, db *sql.DB, width uint) (store.Store, error) {
	return toSchemaWith(ctx, db, width, postgres.Options{})
}

// toSchemaWith is toSchema with what a store is opened with: the memory of the vector index's build.
func toSchemaWith(ctx context.Context, db *sql.DB, width uint, opts postgres.Options) (store.Store, error) {
	start, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	st, err := postgres.NewDimWith(start, db, width, opts)
	if err != nil {
		return nil, err //nolint:wrapcheck // as reachDatabase's
	}
	return st, nil
}

// databaseAbsent tells an error of a database's open that says the database is not on the server — dropped by hand —
// or that the server did not answer in its time: two of the classes doorWord words for a person. The rest refuses a
// start, as the home's does.
func databaseAbsent(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	refused, ok := errors.AsType[*postgres.Error](err)
	return ok && (refused.SQLState == "3D000" || refused.SQLState == "unknown")
}

// doorWord is the server's refusal in a person's words where a start meets the class: what to look at, never
// what the server said. The error is wrapped, so its class is still told apart. A call that ran out of time
// wraps the context's error alone: the driver's says where it dialled — the role, the database, the address.
func doorWord(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("the database did not answer in %s: check the address and that the server runs (%w)", reachTimeout, context.DeadlineExceeded)
	case errors.Is(err, context.Canceled):
		return context.Canceled
	}
	refused, ok := errors.AsType[*postgres.Error](err)
	if !ok {
		return err
	}
	switch refused.SQLState {
	case "unknown":
		return fmt.Errorf("the database does not answer, or its address is wrong; the server sent no code (%w)", err)
	case "28P01", "28000":
		return fmt.Errorf("the server refused the role or its password (%w)", err)
	case "3D000":
		return fmt.Errorf("the database is not on this server (%w)", err)
	case "42501":
		return fmt.Errorf("the role may not make the schema's tables in this database: give it the right, or name the owner's (%w)", err)
	}
	return err
}

// NewLogger builds the process logger from the configured level and format.
func (c *Config) NewLogger() *slog.Logger {
	var level slog.Level
	if err := level.UnmarshalText([]byte(c.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	if c.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// NewService builds the service the server and the CLI share, so that a search
// or a claim over stdio is what it is over HTTP. It holds the store as the interface: whatever door it came by.
// With CAPSA_ADMIN_PASSWORD set the service protects the account of CAPSA_ADMIN_LOGIN from every
// hand's change; with it unset no account is named and none is protected.
func (c *Config) NewService(st store.Store, provider embed.Provider, logger *slog.Logger) (*service.Service, error) {
	reranker, err := c.newReranker()
	if err != nil {
		return nil, err
	}
	svcCfg := service.Config{
		Reranker: reranker, RerankCandidates: c.RerankCandidates, RerankMinScore: c.RerankMinScore, TaskLease: c.TaskLease,
		ConnectionPage: c.ConnectionPage,
		RerankWords:    c.RerankWords, RerankVector: c.RerankVector,
		RerankCacheTTL: c.RerankCacheTTL,
		Tools:          c.Tools, Plugins: c.Plugins,
		EmbeddingsBaseURL:    c.EmbeddingsBaseURL,
		EmbeddingsRecipe:     c.EmbeddingsRecipe,
		NormalisedWords:      c.FTSNorm,
		EmbeddingsUSDPerMTok: c.EmbeddingsUSDPerMTok, RerankUSDPerMTok: c.RerankUSDPerMTok,
		DatabasePerBase: c.DatabasePerBase, OpenDatabase: c.openBaseDatabase, HomeURL: c.DatabaseURL,
		StandTemplate:         c.templateDoor(st),
		TextPDFCommand:        c.TextPDFCommand,
		QueryLogRetentionDays: c.QueryLogRetentionDays,
		TrashDays:             c.TrashDays,
		FileMaxBytes:          c.fileMaxBytes(),
		// The Host's byte budget is the door's (CAPSA_MCP_MAX_RESULT_BYTES): a plugin's answer is fitted by the same.
		MaxResultBytes: c.MaxResultBytes,
	}
	if c.AdminPassword != "" {
		svcCfg.EnvAdmin = c.envAdminLogin()
	}
	svc := service.New(st, provider, logger, svcCfg)
	// The file store of an asset's bytes is opened here, once, by its settings: a bucket or a directory — one
	// store an installation. Neither named: no store, an upload is refused by name and nothing else changes.
	fs, err := c.OpenFileStore()
	if err != nil {
		return nil, err
	}
	svc.SetFileStore(fs)
	svc.SetSources(sourceRegistry())
	// The Tasks plugin is compiled in beside its entry: its extension is attached before the entries are
	// read below, and its rule answers the core's own in the table of the types' rules.
	if err := plugin.Attach(plugin.Tasks.ID, tasks.New()); err != nil {
		return nil, fmt.Errorf("the tasks plugin: %w", err)
	}
	// Every registered extension that takes its Host after its construction is handed the service, once,
	// before the first request (sdk.Hosted); a plugin built with the Host needs nothing here.
	for _, e := range plugin.All {
		if h, ok := e.Ext.(sdk.Hosted); ok {
			h.UseHost(svc)
		}
	}
	return svc, nil
}

// sourceRegistry is the providers a connection is made with — one registry an installation: gdrive, dropbox and
// yandex.
func sourceRegistry() *source.Registry {
	r := &source.Registry{}
	r.Register(gdrive.Name, gdrive.Build)
	r.Register(dropbox.Name, dropbox.Build)
	r.Register(yandex.Name, yandex.Build)
	return r
}

// openBaseDatabase opens a database of the registry as the store a base's requests run on: the home's address with
// the database's name in the path, and the sequence of every open. Its error names the database, never the address.
// It answers the store on PostgreSQL, with no wrapper over it: a wrapper put over a base's store implements
// store.Unwrapper, which the store follows where a statement needs its own type.
func (c *Config) openBaseDatabase(ctx context.Context, database string) (store.Store, error) {
	dsn, err := postgres.InDatabase(c.DatabaseURL, database)
	if err != nil {
		return nil, fmt.Errorf("the database %s: %w", database, err)
	}
	st, _, _, err := c.openDatabase(ctx, dsn, database)
	return st, err
}

// NewProvider builds the embeddings provider: nil (no vector search) when no
// base URL is configured. Its vectors are the configured width (width).
func (c *Config) NewProvider() (embed.Provider, error) {
	if c.EmbeddingsBaseURL == "" {
		return nil, nil
	}
	cfg := &embed.OpenAIConfig{
		BaseURL:     c.EmbeddingsBaseURL,
		APIKey:      c.EmbeddingsAPIKey,
		Model:       c.EmbeddingsModel,
		Dim:         c.width(),
		QueryPrefix: c.EmbeddingsQueryInstruction,
		DocPrefix:   c.EmbeddingsDocPrefix,
		InputType:   c.EmbeddingsInputType,
		// Set only when asked for: the field is not sent at all otherwise.
		DataCollection: c.EmbeddingsDataCollection,
		// Zero is the client's default (embed.DefaultTimeout).
		Timeout: c.EmbeddingsTimeout,
		Report:  c.reporter(),
	}
	openai, err := embed.NewOpenAI(cfg)
	if err != nil {
		return nil, fmt.Errorf("embeddings provider: %w", err)
	}
	var p embed.Provider = openai
	if c.EmbeddingsFallbackURL != "" {
		// The same model, dimensions and prefixes from this one configuration, only the
		// endpoint and its key differing, and one attempt: the fallback is the one more try.
		second := *cfg
		second.BaseURL, second.APIKey, second.Attempts = c.EmbeddingsFallbackURL, c.EmbeddingsFallbackAPIKey, 1
		backup, err := embed.NewOpenAI(&second)
		if err != nil {
			return nil, fmt.Errorf("embeddings fallback: %w", err)
		}
		host := c.EmbeddingsFallbackURL
		if u, err := url.Parse(c.EmbeddingsFallbackURL); err == nil {
			host = u.Host
		}
		p = embed.NewFailover(p, backup, host)
	}
	// Queries are cached, documents pass through: the cache holds vectors, never
	// answers, and names the wrapped provider's model.
	return embed.NewCached(p, embed.DefaultQueryCacheEntries), nil
}
