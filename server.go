package capsa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/adminui"
	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/updatecheck"
)

// Version is the release the binary was built from; `dev` when a build set nothing.
var Version = "dev"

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
	client           *helixdb.Client
	logger           *slog.Logger
	mux              *http.ServeMux
	// checker asks GitHub whether a newer release is out (internal/updatecheck): the worker's
	// goroutine runs its schedule, the admin API's update routes answer it. Nil until wire builds it.
	checker *updatecheck.Checker
	// instructions is what the MCP server tells its clients: the file named by CAPSA_INSTRUCTIONS_FILE, or "" for the built-in text.
	instructions string
	// prunedAt: when the worker last ran the query log's retention; the worker's goroutine alone touches it.
	prunedAt time.Time
	// feed is the change feed's wake: the repository pings it after a write that carried audit rows,
	// and the event streams (docs/mcp.md §6a) read the feed on it.
	feed *feedsignal.Signal
	// nearAfter is where the worker's near pass resumes: the key after its last full page. The worker's goroutine alone touches it.
	nearAfter string
}

// NewServer builds a server; a nil provider means the configured one, an injected one is a test's.
func NewServer(cfg *Config, provider embed.Provider) *Server {
	return &Server{cfg: cfg, providerOverride: provider, feed: feedsignal.New()}
}

// Start wires the server over the client of the HelixDB server: the provider,
// the repository with its startup check, the service and the routes.
func (s *Server) Start(ctx context.Context, client *helixdb.Client, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	s.client, s.logger = client, logger
	// Always validated: a hand-built Config is refused like a loaded one.
	if err := s.cfg.Validate(); err != nil {
		return fmt.Errorf("capsa: configuration: %w", err)
	}
	provider, width, err := s.embeddings(logger)
	if err != nil {
		return err
	}
	return s.wire(ctx, client, provider, width, logger)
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

// wire builds the repository, the service and the routes. The service is the
// same construction as the CLI's: `capsa serve` and `capsa mcp` search alike.
func (s *Server) wire(ctx context.Context, client *helixdb.Client, provider embed.Provider, width uint, logger *slog.Logger) error {
	repo, err := s.cfg.NewRepoAt(ctx, client, width)
	if err != nil {
		// The error is the doctor's own message, as the CLI's is.
		return fmt.Errorf("capsa: configuration: %w", err)
	}
	svc, err := s.cfg.NewService(repo, provider, logger)
	if err != nil {
		return err
	}
	s.svc = svc
	// The writes of this process wake the change feed's reader as they commit.
	repo.SetWake(s.feed)
	if name := svc.RerankerName(); name != "" {
		logger.Info("capsa: reranker on", "reranker", name, "candidates", s.cfg.RerankCandidates)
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
// whose host is not loopback's: the console answers a loopback peer alone, and
// the line says why its first 404 came.
func noteConsoleLoopback(logger *slog.Logger, addr string) {
	if loopbackBind(addr) {
		return
	}
	logger.Info("capsa: the console and the login answer a loopback peer alone", "addr", addr, "hint", bearer.LoopbackHint)
}

// loopbackBind tells whether an address binds loopback alone: `localhost` or a
// loopback IP, with or without its port. A wildcard does not.
func loopbackBind(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (s *Server) routes() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "capsa", "version": BuildVersion()})
	})
	// Ready is the HelixDB server's own readiness: reached, its storage open.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.client.Reach(r.Context()); err != nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "database is not answering")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ready"})
	})
	mux.Handle("/mcp", mcp.New(s.svc, mcp.Options{
		Version: BuildVersion(), Instructions: s.instructions, MaxResultBytes: s.cfg.MaxResultBytes, Groups: s.cfg.Tools, Logger: s.logger,
		Wake: s.feed,
	}).Handler())
	// The console answers a loopback peer alone: 404 from any other, as the three
	// routes of its login; access from outside is the operator's tunnel or proxy.
	// The page is open; the data behind it is not: every /api/admin call carries
	// a session's cookie or the admin token. The root leads to it from loopback.
	refusals := bearer.NewRefusalLog(s.logger)
	api.NewHandler(s.svc).ChecksFrom(s.checker).RefusalsTo(refusals.See).Register(mux)
	bearer.MountLoopbackOnly(mux, bearer.RouteRoot, http.RedirectHandler("/admin/", http.StatusFound), refusals.See)
	bearer.MountLoopbackOnly(mux, bearer.RouteConsole, http.RedirectHandler("/admin/", http.StatusMovedPermanently), refusals.See)
	bearer.MountLoopbackOnly(mux, bearer.RouteConsoleTree, http.StripPrefix("/admin", adminui.Handler()), refusals.See)
	s.mux = mux
}

// Handler returns the HTTP handler of every route.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// RunWorker does the server's periodic work every IndexInterval until ctx is
// done: the janitors always, the pending chunks and the near edges when there
// is a provider, and the query log's fold and retention. The first pass runs at
// start, so a restart releases what ran out while the server was down. The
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
		s.foldQueryLog(ctx)
		s.pruneQueryLog(ctx)
		if first {
			s.relinkOnce(ctx)
			s.fillRanksOnce(ctx)
			s.noteNoUser(ctx)
		}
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
// more than a read's (docs/helixdb.md §6), and once the log is kept there is little to delete.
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

// noteNoUser says at start, once, when nobody can sign in to the console. A
// store that fails here says nothing: the doctor names it.
func (s *Server) noteNoUser(ctx context.Context) {
	users, err := s.svc.ListUsers(ctx)
	if err != nil || len(users) > 0 {
		return
	}
	s.logger.Warn("capsa: no user can sign in to the console; make the first with `capsa user add --login NAME`")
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
// its rank, so the queue sees it. Once a run; a failure waits for the next start.
func (s *Server) fillRanksOnce(ctx context.Context) {
	filled, err := s.svc.FillTaskRanks(ctx)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		s.logger.Warn("capsa: giving tasks their rank at start; the next start tries again", "error", err, "tasks", filled)
	case filled > 0:
		s.logger.Info("capsa: tasks ranked at start", "tasks", filled)
	}
}

// releaseExpiredTasks is one pass of the lease janitor; it needs no provider.
func (s *Server) releaseExpiredTasks(ctx context.Context) {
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

// indexOnce embeds the pending chunks, the waiting episodes' backlog vectors
// first: the consolidation queue is right soon after a burst. A failure is
// logged and left for the next tick: the worker outlives a provider outage.
func (s *Server) indexOnce(ctx context.Context) {
	if n, err := s.svc.EmbedEpisodes(ctx, 256); err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: embedding waiting episodes", "error", err)
		}
	} else if n > 0 {
		s.logger.Info("capsa: embedded waiting episodes", "count", n)
	}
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
// them, behind a cursor. A full page takes about forty seconds on the measured
// server (docs/helixdb.md §5), so one page a tick. A page that failed makes
// the next start from the beginning: what it skipped waits still.
func (s *Server) nearOnce(ctx context.Context) {
	made, next, err := s.svc.NearPass(ctx, s.nearAfter, store.NearPage)
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		s.logger.Warn("capsa: making the near edges", "error", err, "concepts", made)
		next = ""
	}
	s.nearAfter = next
	if made > 0 {
		s.logger.Info("capsa: near edges made", "concepts", made)
	}
}
