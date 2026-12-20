package capsa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/adminui"
	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/metrics"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/updatecheck"
)

// Version is the release the binary was built from; `dev` when a build set nothing.
var Version = "dev"

// The measure of the HTTP door. A request is counted by its method, by the pattern of the route that took it and by
// the class of its status — identifiers from fixed sets, never a path, a slug or a query as a request carried them.
// A request no route took is `other`: an unknown path, a wrong method, a peer or a Host a loopback gate refused.
// A method the door does not name is `other` too.
var (
	httpMethods = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, "other"}
	httpStatus  = []string{"2xx", "3xx", "4xx", "5xx", "other"}
	// httpBuckets are the upper bounds of a request's duration in seconds: eight, from a millisecond to ten seconds.
	httpBuckets = []float64{0.001, 0.005, 0.025, 0.1, 0.25, 1, 2.5, 10}
	// serverPatterns are the routes the server mounts itself, as a ServeMux writes them; the rest are the admin
	// API's table (api.Patterns).
	serverPatterns = []string{"GET /healthz", "GET /readyz", "/mcp", "/admin", "/admin/", "/", "GET /metrics"}
)

// BuildVersion is the version this binary says it is; /healthz and the MCP server answer it.
func BuildVersion() string {
	info, _ := debug.ReadBuildInfo() // nil when the binary carries no build info
	return VersionOf(Version, info)
}

// VersionOf is the one rule of a version's text: `set` when it is not the
// `dev` default, else the main module's version of the build info without its
// leading `v`, else `dev`.
func VersionOf(set string, info *debug.BuildInfo) string {
	if set != "dev" {
		return set
	}
	main := ""
	if info != nil {
		main = info.Main.Version
	}
	// A module version starts with `v` and goes on: `(devel)` and "" do not.
	if v, ok := strings.CutPrefix(main, "v"); ok && v != "" {
		return v
	}
	return "dev"
}

// Server is one capsa process: the MCP endpoint, the admin API, the health
// routes, the worker and the release check.
type Server struct {
	cfg              *Config
	providerOverride embed.Provider
	embed            embed.Provider
	svc              *service.Service
	// store is the store of the door CAPSA_DATABASE_URL names, set by StartStore.
	store  store.Store
	logger *slog.Logger
	mux    *http.ServeMux
	// database is what the door read of the store's database at the start, for the status view to name;
	// nil on a server told nothing. readLedger is how its ledger is read live.
	database   *api.DatabaseFacts
	readLedger ReadLedger
	// checker asks GitHub whether a newer release is out (internal/updatecheck): the worker's
	// goroutine runs its schedule, the admin API's update routes answer it. Nil until wire builds it.
	checker *updatecheck.Checker
	// instructions is the house's own text, sent after the MCP server's agreement: the file named by CAPSA_INSTRUCTIONS_FILE, or "" for the agreement alone.
	instructions string
	// prunedAt: when the worker last ran the query log's retention; the worker's goroutine alone touches it.
	prunedAt time.Time
	// prunedJournalAt: when the worker last ran the journal's retention; the worker's goroutine alone touches it.
	prunedJournalAt time.Time
	// prunedVersionsAt: when the worker last ran the versions' retention; the worker's goroutine alone touches it.
	prunedVersionsAt time.Time
	// purgedTrashAt: when the worker last ran the trash's purge; the worker's goroutine alone touches it.
	// readsWeekAt: when the worker last pruned the record of the weeks; the worker's goroutine alone touches it.
	readsWeekAt   time.Time
	purgedTrashAt time.Time
	// feed is the change feed's wake: the repository pings it after a write that carried audit rows,
	// and the event streams (docs/mcp.md §6a) read the feed on it.
	feed *feedsignal.Signal
	// near is where the worker's near pass resumes, one cursor a database: the key after its last full page. The
	// worker's goroutine alone touches it.
	near service.NearCursors
	// requests and durations are the HTTP door's two series on the process's registry.
	requests  *metrics.Counters
	durations *metrics.Histograms
}

// NewServer builds a server; a nil provider means the configured one, an injected one is a test's.
func NewServer(cfg *Config, provider embed.Provider) *Server {
	return &Server{cfg: cfg, providerOverride: provider, feed: feedsignal.New(), near: service.NearCursors{}}
}

// Start wires the server over the store the door opened: the provider, the service and the routes. The
// database was asked what a start needs and brought to the schema before it ran (Config.NewStore); the
// store is closed by the caller that opened it. After the service stands and before the server listens,
// the administrator the environment names is asserted against the settings.
func (s *Server) Start(ctx context.Context, st store.Store, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	s.store, s.logger = st, logger
	if err := s.cfg.Validate(); err != nil {
		return fmt.Errorf("capsa: configuration: %w", err)
	}
	// The template a base's own database is made from stands at the head before the first base is made; nothing
	// here fails the start.
	s.cfg.EnsureTemplate(ctx, st, logger)
	provider, _, err := s.embeddings(logger)
	if err != nil {
		return err
	}
	if err := s.wire(st, provider, logger); err != nil {
		return err
	}
	if err := s.startDatabases(ctx, logger); err != nil {
		return err
	}
	return s.assertEnvAdmin(ctx)
}

// startDatabases is the start over every base's database: each is brought to the head before the server is ready, as
// the home was. A database that is not on the server — dropped by hand — or does not answer is named in the log,
// identifiers alone, and the start goes on: a request for its base answers 503. Any other refusal is one the home's
// own open ends a start with — an extension missing, a ledger refused, an index that could not be built — and ends
// this one too, naming the database.
func (s *Server) startDatabases(ctx context.Context, logger *slog.Logger) error {
	opened, failed, err := s.svc.StartDatabases(ctx)
	if err != nil {
		return fmt.Errorf("capsa: the start over every base's database: %w", err)
	}
	for _, f := range failed {
		if !databaseAbsent(f.Err) {
			return fmt.Errorf("capsa: the database %s of a base could not be brought to the head: %w", f.Database, f.Err)
		}
		logger.Warn("capsa: the database of a base is not on the server, or does not answer; the start goes on and a request for the base answers 503",
			"database", f.Database, "error", f.Err)
	}
	if opened > 0 || len(failed) > 0 {
		logger.Info("capsa: every base's database brought to the head at the start", "opened", opened, "not_opened", len(failed))
	}
	return nil
}

// assertEnvAdmin is the start's assertion of the first administrator: with CAPSA_ADMIN_PASSWORD set, the
// account of CAPSA_ADMIN_LOGIN is as the settings say (service.AssertEnvAdmin); a store that refuses it
// fails the start. With the password unset nothing is read and nothing is written.
func (s *Server) assertEnvAdmin(ctx context.Context) error {
	if s.cfg.AdminPassword == "" {
		return nil
	}
	if err := s.svc.AssertEnvAdmin(ctx, s.cfg.EnvAdminLogin(), s.cfg.AdminPassword); err != nil {
		return fmt.Errorf("capsa: assert the administrator of the environment: %w", err)
	}
	return nil
}

// DatabaseFrom tells the server what the door read of the store's database at the start, and how its ledger is
// read live, for the status view to name both. It is set before StartStore.
func (s *Server) DatabaseFrom(facts postgres.Facts, read ReadLedger) *Server {
	s.database = &api.DatabaseFacts{Version: facts.Version, Extensions: facts.Extensions}
	s.readLedger = read
	return s
}

// embeddings resolves the provider, the injected one first, and the width its
// vectors have, which the indexes are built at. A nil provider searches by
// words only; the server says so.
func (s *Server) embeddings(logger *slog.Logger) (embed.Provider, uint, error) {
	provider := s.providerOverride
	if provider == nil {
		var err error
		if provider, err = s.cfg.NewProvider(); err != nil {
			return nil, 0, err
		}
	}
	width := s.cfg.VectorWidth()
	if provider != nil && provider.Dim() != s.cfg.width() {
		return nil, 0, fmt.Errorf("embeddings provider %s has %d dimensions; the vector indexes have %d", provider.Name(), provider.Dim(), s.cfg.width())
	}
	if provider != nil {
		width = uint(provider.Dim())
	}
	if provider == nil {
		logger.Warn("capsa: CAPSA_EMBEDDINGS_BASE_URL is empty; searching by words only")
	}
	s.embed = provider
	return provider, width, nil
}

// wire builds the service over the store, and the routes. The service is the
// same construction as the CLI's: the commands that open the database search alike.
func (s *Server) wire(st store.Store, provider embed.Provider, logger *slog.Logger) error {
	s.cfg.Meter.Bind(st)
	svc, err := s.cfg.NewService(st, provider, logger)
	if err != nil {
		return err
	}
	s.svc = svc
	s.declareStoreGauges()
	// The store's switch is the service's: a write carries a chunk's normalised words and a search reads them
	// under one setting. A store the configuration opened has it already; one given by hand takes it here.
	st.SetNormalisedWords(s.cfg.FTSNorm)
	// The writes of this process wake the change feed's reader as they commit — in the home and in a base's own
	// database alike: the service sets the signal on every store it opens.
	svc.SetWake(s.feed)
	if name := svc.RerankerName(); name != "" {
		words, vector := svc.RerankSwitches()
		logger.Info("capsa: reranker on", "reranker", name, "CAPSA_RERANK_WORDS", words, "CAPSA_RERANK_VECTOR", vector, "candidates", s.cfg.RerankCandidates)
	}
	if s.instructions, err = s.cfg.InstructionsText(); err != nil {
		return err
	}
	// The release check is on unless CAPSA_UPDATE_CHECK is off; a Config built
	// by hand is off, so no test asks GitHub.
	s.checker = updatecheck.New(BuildVersion(), s.cfg.UpdateCheck)
	noteConsoleLoopback(logger, s.cfg.HTTPAddr)
	s.routes()
	return nil
}

// noteConsoleLoopback says at start, once, when the server binds an address
// whose host is not loopback's: the console answers a loopback peer under a
// loopback name in Host alone, and the line says why its first 404 came and
// what the way in is.
func noteConsoleLoopback(logger *slog.Logger, addr string) {
	if loopbackBind(addr) {
		return
	}
	logger.Info("capsa: the console and the login answer a loopback peer under a loopback name alone", "addr", addr, "hint", bearer.LoopbackHint)
}

// loopbackBind tells whether an address binds loopback alone: its host, without
// the port, is a loopback name (bearer.LoopbackName). A wildcard does not.
func loopbackBind(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	return bearer.LoopbackName(host)
}

func (s *Server) routes() {
	mux := http.NewServeMux()
	s.declareHTTP()
	mux.Handle("GET /healthz", measured(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "capsa", "version": BuildVersion()})
	})))
	// Ready is the database's own readiness: the store's probe answers it.
	mux.Handle("GET /readyz", measured(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := s.store.Ping(r.Context())
		if err != nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "database is not answering")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ready"})
	})))
	mux.Handle("/mcp", measured(mcp.New(s.svc, &mcp.Options{
		Version: BuildVersion(), Instructions: s.instructions, MaxResultBytes: s.cfg.MaxResultBytes, Groups: s.cfg.Tools, Logger: s.logger,
		Wake: s.feed, FetchAllow: s.cfg.FetchAllow, FileRoots: s.cfg.FileRoots,
	}).Handler()))
	// The console answers a loopback peer under a loopback name in Host alone: 404 from any other, as the three
	// routes of its login; access from outside is the operator's tunnel or proxy, which sends a loopback Host.
	// The page is open; the data behind it is not: every /api/admin call carries
	// a session's cookie or the admin token. The root leads to it from loopback.
	refusals := bearer.NewRefusalLog(s.logger)
	handler := api.NewHandler(s.svc).ChecksFrom(s.checker).RefusalsTo(refusals.See).MeasureWith(measured).Trusting(s.cfg.TrustedProxies)
	if s.database != nil {
		handler.DatabaseFrom(*s.database, s.readLedger)
	}
	handler.Register(mux)
	bearer.MountLoopbackOnly(mux, bearer.RouteRoot, measured(http.RedirectHandler("/admin/", http.StatusFound)), refusals.See)
	bearer.MountLoopbackOnly(mux, bearer.RouteConsole, measured(http.RedirectHandler("/admin/", http.StatusMovedPermanently)), refusals.See)
	bearer.MountLoopbackOnly(mux, bearer.RouteConsoleTree, measured(http.StripPrefix("/admin", adminui.Handler())), refusals.See)
	// The counts of this process, as Prometheus reads them: to a loopback peer alone, as the login's routes are — no
	// bearer, no cookie — so a proxy in front never shows them.
	bearer.MountLoopbackOnly(mux, bearer.RouteMetrics, measured(metrics.Default().Handler()), refusals.See)
	s.mux = mux
}

// declareHTTP declares the HTTP door's two series on the process's registry: their `route` label takes the patterns
// the server mounts and the admin API's table (api.Patterns), without their methods, and `other`. A server in a
// process that declared them already declares the same series again.
func (s *Server) declareHTTP() {
	m := metrics.Default()
	patterns := append(slices.Clone(serverPatterns), api.Patterns()...)
	routes := make([]string, 0, len(patterns)+1)
	routes = append(routes, "other")
	for _, pattern := range patterns {
		routes = append(routes, routeOf(pattern))
	}
	labels := []metrics.Label{{Name: "method", Values: httpMethods}, {Name: "route", Values: routes}, {Name: "status", Values: httpStatus}}
	s.requests = m.Counters("capsa_http_requests_total", "The HTTP requests, by method, by the pattern of the route and by the class of the status.", labels...)
	s.durations = m.Histograms("capsa_http_request_duration_seconds", "The duration of an HTTP request in seconds.", httpBuckets, labels...)
}

var (
	gaugesOnce sync.Once
	// lastService is the service of the last server wired in the process: what the two gauges of the store read.
	lastService atomic.Pointer[service.Service]
)

// gaugeTimeout bounds each of the two counts of a scrape, in a context of their own.
const gaugeTimeout = 5 * time.Second

// declareStoreGauges binds the two gauges of the store to this server's service and declares them once on the
// process's registry: they stand in a body from the first server wired in the process. Each is read at every
// scrape — one count over the chunks — and a store that does not answer in time stands as NaN.
func (s *Server) declareStoreGauges() {
	lastService.Store(s.svc)
	gaugesOnce.Do(func() {
		m := metrics.Default()
		m.Gauge("capsa_pending_chunks", "The chunks that wait for a vector of the configured identity.", gaugeOf((*service.Service).PendingChunks))
		m.Gauge("capsa_stale_embeddings", "The chunks whose vector was made by another identity and wait to be made again.", gaugeOf((*service.Service).StaleEmbeddings))
	})
}

// gaugeOf is the reader of one count of the last server's service: a scrape waits for it no longer than
// gaugeTimeout.
func gaugeOf(read func(*service.Service, context.Context) (int, error)) func() float64 {
	return func() float64 {
		svc := lastService.Load()
		if svc == nil {
			return math.NaN()
		}
		ctx, cancel := context.WithTimeout(context.Background(), gaugeTimeout)
		defer cancel()
		n, err := read(svc, ctx)
		if err != nil {
			return math.NaN()
		}
		return float64(n)
	}
}

// routeOf is a pattern without its method: what the `route` label names.
func routeOf(pattern string) string {
	if _, path, found := strings.Cut(pattern, " "); found {
		return path
	}
	return pattern
}

// routeKey holds, for one request, the pattern of the route that took it — a *string the route's wrapper fills.
type routeKey struct{}

// measured wraps a route's handler: reached, it names the pattern the mux matched. It is read before the handler
// runs, for a handler's own mux — the console's files, the twin of a loopback route — names another.
func measured(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen, ok := r.Context().Value(routeKey{}).(*string); ok {
			*seen = routeOf(r.Pattern)
		}
		h.ServeHTTP(w, r)
	})
}

// counted wraps every route: each request is counted and its duration observed by its method, its route and the
// class of its status. The status is the one the handler wrote first, 200 when it wrote none.
func (s *Server) counted(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := ""
		start := time.Now()
		rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), routeKey{}, &seen)))
		method, route, status := r.Method, seen, "other"
		if !slices.Contains(httpMethods, method) {
			method = "other"
		}
		if route == "" {
			route = "other"
		}
		switch rec.status / 100 {
		case 2, 3, 4, 5:
			status = fmt.Sprintf("%dxx", rec.status/100)
		}
		s.requests.With(method, route, status).Inc()
		s.durations.With(method, route, status).Observe(time.Since(start).Seconds())
	})
}

// statusWriter is the ResponseWriter of a counted request: it keeps the first status its handler wrote and lets
// the rest through as it was.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == http.StatusOK {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	return w.ResponseWriter.Write(p) //nolint:wrapcheck // the writer's own answer, as the handler would have had it
}

// Flush is the wrapped writer's where it has one: a stream is flushed as it was.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap gives the writer that was wrapped, for a ResponseController.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Handler returns the HTTP handler of every route, each request counted. A server that did not start has none:
// the routes are made by Start, and nothing is served before it.
func (s *Server) Handler() http.Handler {
	if s.mux == nil {
		return nil
	}
	return s.counted(s.mux)
}

// CloseBaseStores closes the stores of the bases in a database of their own: the server's end, before the home is
// closed. The home is the caller's that opened it.
func (s *Server) CloseBaseStores() error {
	if s.svc == nil {
		return nil
	}
	if err := s.svc.CloseBaseStores(); err != nil {
		return fmt.Errorf("the stores of the bases: %w", err)
	}
	return nil
}

// RunWorker does the server's periodic work every IndexInterval until ctx is
// done: the janitors always — the lease one only while the tasks plugin is on
// —, the webhooks' delivery, the plugins' rows read again, the normalised words of the chunks that
// wait for them, the pending chunks and the near edges when there is a
// provider, the fold and the retentions — the query log's, the journal's, the versions' when a setting names
// how many are kept — the trash's purge when CAPSA_TRASH_DAYS names its days, and the record of the
// weeks when a week has closed. The first pass runs at start, so a restart releases what ran out
// while the server was down. The
// release check runs beside it on a schedule of its own — a minute after the
// start, then once a day — in a goroutine that ends with the same ctx.
func (s *Server) RunWorker(ctx context.Context) error {
	go s.checker.Run(ctx)
	// A hand-built Config may leave the interval at zero: then the start pass is the only one.
	var ticks <-chan time.Time
	if s.cfg.IndexInterval > 0 {
		ticker := time.NewTicker(s.cfg.IndexInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for first := true; ; first = false {
		s.releaseExpiredTasks(ctx)
		s.expireSessions(ctx)
		s.deliverWebhooks(ctx)
		s.svc.CloseIdleBaseStores()
		s.foldQueryLog(ctx)
		s.pruneQueryLog(ctx)
		s.pruneJournal(ctx)
		s.pruneVersions(ctx)
		s.purgeTrash(ctx)
		s.pruneReadsWeekly(ctx)
		s.reloadPlugins(ctx)
		if first {
			s.relinkOnce(ctx)
			s.fillRanksOnce(ctx)
			s.noteNoUser(ctx)
		}
		s.normOnce(ctx)
		if s.embed != nil {
			s.indexOnce(ctx)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
		}
	}
}

// queryLogPruneInterval is how often the worker runs the query log's retention:
// on the first pass, then not more than once an hour. A delete's page costs
// more than a read's, and once the log is kept there is little to delete.
const queryLogPruneInterval = time.Hour

// foldQueryLog is one pass of the query log's fold: a page of rows goes into
// the statistics' counters, whatever the retention. A failure is one line and
// never stops the worker: the next pass folds.
func (s *Server) foldQueryLog(ctx context.Context) {
	n, err := s.svc.FoldQueryLog(ctx, store.QueryLogFoldPage)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: folding the query log", "error", err)
		}
		return
	}
	if n > 0 {
		s.logger.Info("capsa: query log rows folded", "count", n)
	}
}

// pruneQueryLog is the retention's pass, after the fold: at most ten pages a
// run, and at 0 nothing is deleted. A failure is one line and never stops the
// worker.
func (s *Server) pruneQueryLog(ctx context.Context) {
	days := s.cfg.QueryLogRetentionDays
	if days <= 0 || (!s.prunedAt.IsZero() && time.Since(s.prunedAt) < queryLogPruneInterval) {
		return
	}
	now := time.Now()
	s.prunedAt = now
	n, err := s.svc.PruneQueryLog(ctx, now.Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: pruning the query log", "error", err)
		}
		return
	}
	if n > 0 {
		s.logger.Info("capsa: query log rows pruned", "count", n)
	}
}

// pruneJournal is the journal's retention, the query log's twin: at most ten pages a run, at 0 nothing is
// deleted, and never more often than once an hour after a pass — unless the pass stopped at its cap with
// a page still full: the worker's next pass goes on, and the hour's wait begins once no expired row stands.
// A failure is one line and never stops the worker.
func (s *Server) pruneJournal(ctx context.Context) {
	days := s.cfg.JournalRetentionDays
	if days <= 0 || (!s.prunedJournalAt.IsZero() && time.Since(s.prunedJournalAt) < queryLogPruneInterval) {
		return
	}
	now := time.Now()
	s.prunedJournalAt = now
	n, more, err := s.svc.PruneJournal(ctx, now.Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: pruning the journal", "error", err)
		}
		return
	}
	if n > 0 {
		s.logger.Info("capsa: journal rows pruned", "count", n)
	}
	if more {
		s.prunedJournalAt = time.Time{} // expired rows still stand: the next pass of the worker goes on
	}
}

// pruneVersions is the versions' retention, run only while CAPSA_VERSIONS_KEEP names a number: one statement in each
// database — the home's and every base's — deleting at most a page, and never more often than once an hour after a
// pass; a pass that came back full goes on at the worker's next pass, and the hour's wait begins once no version
// stands to go. With the setting unset or 0 the pass does not run and no row is deleted. A failure is one line and
// never stops the worker.
func (s *Server) pruneVersions(ctx context.Context) {
	keep := s.cfg.VersionsKeep
	if keep <= 0 || (!s.prunedVersionsAt.IsZero() && time.Since(s.prunedVersionsAt) < queryLogPruneInterval) {
		return
	}
	s.prunedVersionsAt = time.Now()
	gone, more, err := s.svc.PruneVersions(ctx, keep)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: pruning the versions", "error", err)
		}
		return
	}
	for _, g := range gone {
		base := g.Slug
		if base == "" {
			base = "home" // the home's database, where many bases stand: the count is the database's
		}
		s.logger.Info("capsa: versions pruned", "count", g.Count, "base", base)
	}
	if more {
		s.prunedVersionsAt = time.Time{} // versions still stand to go: the next pass of the worker goes on
	}
}

// noteNoUser says at start, once, when nobody can sign in to the console. A
// store that fails here says nothing: the doctor names it.
func (s *Server) noteNoUser(ctx context.Context) {
	users, err := s.svc.ListUsers(ctx)
	if err != nil || len(users) > 0 {
		return
	}
	s.logger.Warn("capsa: no user can sign in to the console; make the first with `capsa user add --login NAME`")
}

// purgeTrash is the trash's purge, run while CAPSA_TRASH_DAYS names a number: one bounded request in each
// database — the home's and every base's — deleting for good the concepts in the trash whose delete is older
// than that many days, with an audit row each; a concept a live lease sits on waits for the lease to run out.
// Never more often than once an hour after a pass; a pass that came back full goes on at the worker's next
// pass. With the setting at 0 — a Config built by hand; the loader refuses it — the pass does not run and
// nothing is purged. A failure is one line and never stops the worker.
func (s *Server) purgeTrash(ctx context.Context) {
	days := s.cfg.TrashDays
	if days <= 0 || (!s.purgedTrashAt.IsZero() && time.Since(s.purgedTrashAt) < queryLogPruneInterval) {
		return
	}
	s.purgedTrashAt = time.Now()
	gone, more, err := s.svc.PurgeTrash(ctx, time.Now().Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: purging the trash", "error", err)
		}
		return
	}
	for _, g := range gone {
		base := g.Slug
		if base == "" {
			base = "home" // the home's database, where many bases stand: the count is the database's
		}
		s.logger.Info("capsa: concepts purged", "count", g.Purged, "held", g.Held, "base", base)
	}
	if more {
		s.purgedTrashAt = time.Time{} // concepts older than the bound still stand: the next pass of the worker goes on
	}
}

// pruneReadsWeekly is the record of the weeks: the rows of a week older than eight are pruned — in the home and in
// every base's own database. No row is written here: a read writes its own week's row. Asked at the start and not
// more often than once an hour after a pass. A server without the worker runs no prune. A failure is one line and
// never stops the worker: the next pass prunes.
func (s *Server) pruneReadsWeekly(ctx context.Context) {
	if !s.readsWeekAt.IsZero() && time.Since(s.readsWeekAt) < queryLogPruneInterval {
		return
	}
	s.readsWeekAt = time.Now()
	out, err := s.svc.ReadsWeeklyPass(ctx, time.Now())
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: pruning the record of the weeks", "error", err)
		}
		return
	}
	for _, d := range out.Databases {
		base := d.Database
		if base == "" {
			base = "home" // the home's database, where many bases stand: the count is the database's
		}
		s.logger.Info("capsa: weeks of reads pruned", "week", out.Week.Format("2006-01-02"), "pruned", d.Pruned, "base", base)
	}
}

// relinkOnce is the relink pass at start, for a write that stopped between its
// two steps. Once a run, never on a timer: a write keeps the links current. A
// failure is logged and left for the next start.
func (s *Server) relinkOnce(ctx context.Context) {
	bundles, edges, err := s.svc.RelinkAll(ctx)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		s.logger.Warn("capsa: relinking at start; the next start tries again", "error", err, "bundles", bundles, "edges", edges)
	case edges > 0:
		s.logger.Info("capsa: relinked at start", "bundles", bundles, "edges", edges)
	}
}

// fillRanksOnce gives every task written before the rank existed `created_at` as
// its rank, so the queue sees it. Once a run, and only while the tasks plugin
// is on; a failure waits for the next start.
func (s *Server) fillRanksOnce(ctx context.Context) {
	if !s.svc.PluginOn(plugin.Tasks.ID) { //nolint:contextcheck // the plugins' state is held in memory: no table is read for a pass
		return
	}
	filled, err := s.svc.FillTaskRanks(ctx)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		s.logger.Warn("capsa: giving tasks their rank at start; the next start tries again", "error", err, "tasks", filled)
	case filled > 0:
		s.logger.Info("capsa: tasks ranked at start", "tasks", filled)
	}
}

// releaseExpiredTasks is one pass of the lease janitor; it needs no provider. It
// runs only while the tasks plugin is on: a lease that ran out is kept until the
// plugin is on again, and the next pass takes it.
func (s *Server) releaseExpiredTasks(ctx context.Context) {
	if !s.svc.PluginOn(plugin.Tasks.ID) { //nolint:contextcheck // the plugins' state is held in memory: no table is read for a pass
		return
	}
	n, err := s.svc.ReleaseExpiredTasks(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: releasing expired task leases", "error", err)
		}
		return
	}
	if n > 0 {
		s.logger.Info("capsa: tasks released whose lease ran out", "count", n)
	}
}

// reloadPlugins reads the plugins' rows again, once a tick: another process's
// word. A failed read is the service's one line, and every plugin stands in its
// default until the next ask.
func (s *Server) reloadPlugins(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	_ = s.svc.ReloadPlugins(ctx)
}

// deliverWebhooks is one pass of the webhooks' delivery: the changes after each token's cursor are posted to
// the webhook it names, signed, identifiers alone. It needs no provider — a janitor's place — and a write
// waits for none of it: the pass reads the feed behind the cursor the token keeps. A failure is one line of
// counts and the token's name, and the next pass comes again under the backoff.
func (s *Server) deliverWebhooks(ctx context.Context) {
	st, err := s.svc.WebhookPass(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: the webhooks' pass", "error", err)
		}
		return
	}
	if st.Posted > 0 || st.Failed > 0 {
		s.logger.Info("capsa: webhooks delivered", "tokens", st.Tokens, "posted", st.Posted, "failed", st.Failed, "given_up", st.GivenUp)
	}
}

// expireSessions is one pass of the session janitor; it needs no provider.
func (s *Server) expireSessions(ctx context.Context) {
	n, err := s.svc.ExpireSessions(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: expiring sessions", "error", err)
		}
		return
	}
	if n > 0 {
		s.logger.Info("capsa: sessions removed whose end passed", "count", n)
	}
}

// normOnce makes the normalised words of the chunks that wait for them — written while CAPSA_FTS_NORM was off —
// page by awaited page. With the setting off nothing is sent. A failure is one line and is left to the next tick:
// meanwhile the word search finds those chunks through their text.
func (s *Server) normOnce(ctx context.Context) {
	n, err := s.svc.NormalisedWordsPass(ctx, 256)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		s.logger.Warn("capsa: making the chunks' normalised words", "error", err)
	case n > 0:
		s.logger.Info("capsa: normalised words made", "count", n)
	}
}

// indexOnce embeds the pending chunks. A failure is logged and left for the
// next tick: the worker outlives a provider outage.
func (s *Server) indexOnce(ctx context.Context) {
	pass, err := s.svc.IndexPass(ctx, 256)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		// Identifiers, as everywhere in this log.
		attrs := []any{"error", err, "embedded", pass.Embedded, "failed", pass.Failed}
		if len(pass.FailedPaths) > 0 {
			attrs = append(attrs, "paths", pass.FailedPaths)
		}
		s.logger.Warn("capsa: indexing pending chunks", attrs...)
	case pass.Failed > 0:
		// Identifiers only; the chunks stay pending, and the next pass tries again.
		s.logger.Warn("capsa: chunks the provider did not embed stay pending; the next pass tries them again",
			"failed", pass.Failed, "paths", pass.FailedPaths, "error", pass.First)
	}
	if s.embed != nil {
		s.nearOnce(ctx)
	}
}

// nearOnce makes the near edges of one page of the concepts that wait for
// them, behind a cursor — one a database, in every database: a page of one
// database moves no other's. A full page takes about forty seconds on the measured
// server, so one page a tick. A page that failed makes
// the next start of its database from the beginning: what it skipped waits still.
func (s *Server) nearOnce(ctx context.Context) {
	if s.near == nil {
		s.near = service.NearCursors{} // a Server built by hand
	}
	made, err := s.svc.NearPassEvery(ctx, s.near, store.NearPage)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		s.logger.Warn("capsa: making the near edges", "error", err, "concepts", made)
	}
	if made > 0 {
		s.logger.Info("capsa: near edges made", "concepts", made)
	}
}
