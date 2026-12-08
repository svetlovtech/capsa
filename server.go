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
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Version is the release the binary was built from. GoReleaser sets it with
// -ldflags "-X github.com/svetlovtech/capsa.Version=..."; a build that sets
// nothing — a `go install` at a tag, a build of a checkout by hand — keeps
// `dev`, and every place that answers a version goes through BuildVersion.
var Version = "dev"

// BuildVersion is the version this binary says it is: Version when a release
// build set it, and otherwise what the build info says of the main module —
// `0.2.0` from `go install github.com/svetlovtech/capsa/cmd/capsa@v0.2.0` —
// or `dev` when neither does (VersionOf). /healthz and the MCP server's
// implementation answer it.
func BuildVersion() string {
	info, _ := debug.ReadBuildInfo() // nil when the binary carries no build info
	return VersionOf(Version, info)
}

// VersionOf is the one rule of a version's text: `set` — what a build set
// with -ldflags — whenever it is not the `dev` default; else the main
// module's version of the build info without its leading `v`, a tag's
// (`v0.2.0`) or a pseudo-version's (`v0.2.1-0.20261206…`) — a build of
// a clone names its commit that way. `(devel)` — a build with
// `-buildvcs=false` — an empty version and no build info are `dev`.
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

// Server is one capsa process over one HelixDB server: the MCP endpoint
// (/mcp), the admin API (/api/admin), the health routes and the worker.
type Server struct {
	cfg              *Config
	providerOverride embed.Provider
	embed            embed.Provider
	svc              *service.Service
	client           *helixdb.Client
	logger           *slog.Logger
	mux              *http.ServeMux
	// instructions is what the MCP server tells its clients: the file named
	// by CAPSA_INSTRUCTIONS_FILE, or "" for the built-in text.
	instructions string
	// prunedAt is when the worker last ran the query log's retention; zero
	// until its first pass. The worker's goroutine alone reads and writes it.
	prunedAt time.Time
}

// NewServer builds a server. provider nil means the configured embeddings
// provider; a provider is how the tests inject a fake one.
func NewServer(cfg *Config, provider embed.Provider) *Server {
	return &Server{cfg: cfg, providerOverride: provider}
}

// Start wires the server over the client of the HelixDB server: the
// embeddings provider, the repository with its startup check (the indexes),
// the service and the routes. There is no content check: capsa stores
// plaintext and seals nothing.
func (s *Server) Start(ctx context.Context, client *helixdb.Client, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	s.client, s.logger = client, logger
	// Always: a hand-built Config with an injected provider (the tests) is
	// refused like a loaded one, not served with a setting nobody checked.
	if err := s.cfg.Validate(); err != nil {
		return fmt.Errorf("capsa: configuration: %w", err)
	}
	provider, width, err := s.embeddings(logger)
	if err != nil {
		return err
	}
	return s.wire(ctx, client, provider, width, logger)
}

// embeddings resolves the server's embeddings provider: the injected one
// (how the tests inject a fake), else the configured one — and the width
// its vectors have, the indexes built at. The provider's vectors are the
// configured width (CAPSA_EMBEDDINGS_DIM, the shipped 512 when unset): the
// store takes it from the provider — the one a test injected too — and the
// indexes are built at it. A nil provider searches by words only; the
// server says so.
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

// wire builds the repository (the indexes are its startup check), the
// service, and mounts the routes. The service is the same construction as
// the CLI's (Config.NewService): what `capsa serve` searches and claims
// with is what `capsa mcp` does.
func (s *Server) wire(ctx context.Context, client *helixdb.Client, provider embed.Provider, width uint, logger *slog.Logger) error {
	repo, err := s.cfg.NewRepoAt(ctx, client, width)
	if err != nil {
		// The indexes are the server's to have: the error is the doctor's
		// own message, as the CLI's is (cli.wire).
		return fmt.Errorf("capsa: configuration: %w", err)
	}
	svc, err := s.cfg.NewService(repo, provider, logger)
	if err != nil {
		return err
	}
	s.svc = svc
	if name := svc.RerankerName(); name != "" {
		logger.Info("capsa: reranker on", "reranker", name, "candidates", s.cfg.RerankCandidates)
	}
	if s.instructions, err = s.cfg.InstructionsText(); err != nil {
		return err
	}
	noteConsoleLoopback(logger, s.cfg.HTTPAddr)
	s.routes()
	return nil
}

// noteConsoleLoopback says at start, once, when the server binds an address
// whose host is not loopback's — `:8116`, `0.0.0.0:8116`, the compose file's
// bind: the console and the login answer a loopback peer alone, and behind a
// published port the browser's request arrives from the gateway's address
// and is refused — with a line in this log, which says why. It is read
// before that first 404. A loopback bind prints nothing.
func noteConsoleLoopback(logger *slog.Logger, addr string) {
	if loopbackBind(addr) {
		return
	}
	logger.Info("capsa: the console and the login answer a loopback peer alone", "addr", addr, "hint", bearer.LoopbackHint)
}

// loopbackBind tells whether an address — CAPSA_HTTP_ADDR — binds loopback
// alone: `localhost`, or a loopback IP with or without its port. An empty
// host (`:8116`), a wildcard (`0.0.0.0`, `::`) and any other name do not.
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

// routes mounts /healthz, /readyz, /mcp and the admin API.
func (s *Server) routes() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "capsa", "version": BuildVersion()})
	})
	// Ready is the HelixDB server's own readiness: reached, its storage
	// open. A process whose indexes were built at its start needs nothing
	// else.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.client.Reach(r.Context()); err != nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "database is not answering")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ready"})
	})
	mux.Handle("/mcp", mcp.New(s.svc, mcp.Options{
		Version: BuildVersion(), Instructions: s.instructions, MaxResultBytes: s.cfg.MaxResultBytes, Groups: s.cfg.Tools, Logger: s.logger,
	}).Handler())
	// The console answers a loopback peer alone: 404 from
	// any other, as the three routes of its login. Access from outside is
	// the operator's tunnel or proxy, which stands on loopback. The page is
	// static and open; the data behind it is not: every /api/admin call it
	// makes carries a session's cookie or the admin token the user enters.
	// A refusal is one line in the log (bearer.RefusalLog): before, a console
	// that answered 404 behind a published port left no trace of why. The
	// root leads to the console from loopback, and is refused like the rest.
	refusals := bearer.NewRefusalLog(s.logger)
	api.NewHandler(s.svc).RefusalsTo(refusals.See).Register(mux)
	bearer.MountLoopbackOnly(mux, bearer.RouteRoot, http.RedirectHandler("/admin/", http.StatusFound), refusals.See)
	bearer.MountLoopbackOnly(mux, bearer.RouteConsole, http.RedirectHandler("/admin/", http.StatusMovedPermanently), refusals.See)
	bearer.MountLoopbackOnly(mux, bearer.RouteConsoleTree, http.StripPrefix("/admin", adminui.Handler()), refusals.See)
	s.mux = mux
}

// Handler returns the HTTP handler of every route.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// RunWorker does the server's periodic work every IndexInterval until ctx
// is done: the task leases and the sessions that ran out are removed,
// always, and the chunks a write or an import left pending are embedded when
// there is a provider. The first pass runs at start, so a restart releases
// what ran out while the server was down without waiting an interval,
// relinks every bundle once (relinkOnce), gives the tasks written before
// the rank existed theirs (fillRanksOnce) and says when nobody can sign in
// to the console (noteNoUser). The query log is kept too: each pass folds a
// page of it into the statistics' counters, and the retention
// (CAPSA_QUERYLOG_RETENTION_DAYS) deletes the folded rows older than it —
// on the first pass, then once an hour. Nothing is rebuilt here: a chunk's
// words are in the word search index from its write.
func (s *Server) RunWorker(ctx context.Context) error {
	// A hand-built Config may leave the interval at zero: then the start pass
	// is the only one, and the worker still ends with ctx.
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

// queryLogPruneInterval is how often the worker runs the query log's
// retention: on the first pass, then not more than once an hour. A delete's
// page costs more than a read's, and more as the label is large — 56 ms
// behind 1,000 rows, 205 / 320 ms p50 / p95 behind 100,000, where the fold's
// is 55 ms at any depth (docs/helixdb.md §6, 2026-12-05) — and once the log
// is kept there is little to delete: ten pages an hour is ten thousand rows,
// and the rest is the next hour's.
const queryLogPruneInterval = time.Hour

// foldQueryLog is one pass of the query log's fold: a page of rows
// (store.QueryLogFoldPage) goes into the statistics' counters, whatever the
// retention — 0 keeps every row and still folds, for the statistics need
// it. Rows younger than the store's minute of grace stay for the next page.
// A failure is one line with the error's code, as the lease janitor's is,
// and never stops the worker: the next pass folds. It needs no embeddings
// provider.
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

// pruneQueryLog is the retention's pass, after the fold: the folded rows
// older than CAPSA_QUERYLOG_RETENTION_DAYS are deleted — at most ten pages a
// run, the rest the next one's — and a row no fold counted is never deleted
// (the store's rule). It runs on the first pass and then once an hour
// (queryLogPruneInterval); at 0 nothing is deleted. A failure is one line
// with the error's code and never stops the worker.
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

// noteNoUser says at start, once, when nobody can sign in to the console:
// no route makes a user, so the first is the command line's. A store that
// fails here says nothing — the doctor names it.
func (s *Server) noteNoUser(ctx context.Context) {
	users, err := s.svc.ListUsers(ctx)
	if err != nil || len(users) > 0 {
		return
	}
	s.logger.Warn("capsa: no user can sign in to the console; make the first with `capsa user add --login NAME`")
}

// relinkOnce is the relink pass at start: every bundle's links are made
// again from its stored files, for a write that stopped between its two
// steps. Once a run, and never on a timer: a write keeps the links current
// from here. A failure is logged and left for the next start.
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

// fillRanksOnce is the rank pass at start: every task written
// before the rank existed gets `created_at` as its rank, so the queue — the
// board's order — sees it; a task never slips past «next» for want of a
// rank. Once a run, and idempotent: a second start finds nothing. A failure
// is logged and left for the next start.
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

// releaseExpiredTasks is one pass of the lease janitor: a task whose holder
// went silent goes back to open. It needs no embeddings provider.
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

// expireSessions is one pass of the session janitor, beside the lease one:
// a session whose end passed is removed, and the cookie that carried it is
// a dead one from then on. It needs no embeddings provider.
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

// indexOnce embeds the pending chunks: one pass over them, the ones the
// provider refuses left for the next. The waiting episodes get their backlog
// vectors first, so the consolidation queue is right soon after a burst,
// before an inbox read. A failure is logged and left for the next tick: the
// worker outlives a provider outage.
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
		// The chunks the pass had tried alone before it gave up are named
		// with the error — identifiers, as everywhere in this log.
		attrs := []any{"error", err, "embedded", pass.Embedded, "failed", pass.Failed}
		if len(pass.FailedPaths) > 0 {
			attrs = append(attrs, "paths", pass.FailedPaths)
		}
		s.logger.Warn("capsa: indexing pending chunks", attrs...)
	case pass.Failed > 0:
		// Identifiers only: the concepts, and the provider's own reason for
		// the first refusal. The chunks stay pending; the next pass tries again.
		s.logger.Warn("capsa: chunks the provider did not embed stay pending; the next pass tries them again",
			"failed", pass.Failed, "paths", pass.FailedPaths, "error", pass.First)
	}
}
