package capsa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/svetlovtech/capsa/internal/adminui"
	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Version is the release the binary was built from (set with -ldflags
// "-X main.version=..." at release time).
var Version = "dev"

// Server is one capsa process over one database: the MCP endpoint (/mcp),
// the admin API (/api/admin), the health routes and the indexing worker.
type Server struct {
	cfg              *Config
	providerOverride embed.Provider
	embed            embed.Provider
	svc              *service.Service
	pool             *pgxpool.Pool
	logger           *slog.Logger
	mux              *http.ServeMux
	// instructions is what the MCP server tells its clients: the file named
	// by CAPSA_INSTRUCTIONS_FILE, or "" for the built-in text.
	instructions string
}

// NewServer builds a server. provider nil means the configured embeddings
// provider; a provider is how the tests inject a fake one.
func NewServer(cfg *Config, provider embed.Provider) *Server {
	return &Server{cfg: cfg, providerOverride: provider}
}

// Start wires the server over the pool: the embeddings provider, the
// repository with its content check, the service and the routes.
func (s *Server) Start(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	s.pool, s.logger = pool, logger
	// Always: a hand-built Config with an injected provider (the tests) is
	// refused like a loaded one, not served with a setting nobody checked.
	if err := s.cfg.Validate(); err != nil {
		return fmt.Errorf("capsa: configuration: %w", err)
	}
	provider := s.providerOverride
	if provider == nil {
		var err error
		if provider, err = s.cfg.NewProvider(); err != nil {
			return err
		}
	}
	if provider != nil && provider.Dim() != store.VectorDim {
		return fmt.Errorf("embeddings provider %s has %d dimensions; the stored vectors have %d", provider.Name(), provider.Dim(), store.VectorDim)
	}
	if provider == nil {
		logger.Warn("capsa: CAPSA_EMBEDDINGS_BASE_URL is empty; searching full-text only")
	}
	s.embed = provider

	repo, err := s.cfg.NewRepo(ctx, pool)
	if err != nil {
		return err
	}
	// Refuse to start with a key that cannot open the stored content, or with
	// sealed content and no key; report what is still in plaintext.
	counts, err := repo.CheckContent(ctx)
	if err != nil {
		return fmt.Errorf("capsa: content check at startup: %w", err)
	}
	switch {
	case !repo.Enabled():
	case counts.Plain > 0:
		logger.Warn("capsa: content values are still in plaintext (rows written before the key was set); run `capsa encrypt` to seal them",
			"plain", counts.Plain, "sealed", counts.Sealed, "key", repo.KeyID())
	default:
		logger.Info("capsa: content sealed at rest (AES-256-GCM); full-text search is off", "values", counts.Sealed, "key", repo.KeyID())
	}
	// The same construction as the CLI's service (Config.NewService): what
	// `capsa serve` searches and claims with is what `capsa mcp` does.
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
	s.routes()
	return nil
}

// routes mounts /healthz, /readyz, /mcp and the admin API.
func (s *Server) routes() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "capsa", "version": Version})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.pool.Ping(r.Context()); err != nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "database is not answering")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ready"})
	})
	mux.Handle("/mcp", mcp.New(s.svc, mcp.Options{
		Version: Version, Instructions: s.instructions, MaxResultBytes: s.cfg.MaxResultBytes, Groups: s.cfg.Tools, Logger: s.logger,
	}).Handler())
	api.NewHandler(s.svc).Register(mux)
	// The admin page is static and open; the data behind it is not: every
	// /api/admin call it makes needs the admin token the user enters.
	mux.Handle("GET /admin", http.RedirectHandler("/admin/", http.StatusMovedPermanently))
	mux.Handle("GET /admin/", http.StripPrefix("/admin", adminui.Handler()))
	s.mux = mux
}

// Handler returns the HTTP handler of every route.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// Service returns the wired service (the CLI subcommands work through it).
func (s *Server) Service() *service.Service { return s.svc }

// RunWorker does the server's periodic work every IndexInterval until ctx
// is done: the task leases that ran out are released, always, and the chunks
// a write or an import left pending are embedded when there is a provider.
// The first pass runs at start, so a restart releases what ran out while the
// server was down without waiting an interval. The stored full-text vectors
// are brought to the store's shape at start too, once (backfillFTS).
func (s *Server) RunWorker(ctx context.Context) error {
	s.backfillFTS(ctx)
	// A hand-built Config may leave the interval at zero: then the start pass
	// is the only one, and the worker still ends with ctx.
	var ticks <-chan time.Time
	if s.cfg.IndexInterval > 0 {
		ticker := time.NewTicker(s.cfg.IndexInterval)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		s.releaseExpiredTasks(ctx)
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

// indexOnce embeds the pending chunks until none are left or a batch fails.
// The waiting episodes get their backlog vectors first, so the consolidation
// queue is right soon after a burst, before an inbox read. A failure is
// logged and left for the next tick: the worker outlives a provider outage.
func (s *Server) indexOnce(ctx context.Context) {
	if n, err := s.svc.EmbedEpisodes(ctx, 256); err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("capsa: embedding waiting episodes", "error", err)
		}
	} else if n > 0 {
		s.logger.Info("capsa: embedded waiting episodes", "count", n)
	}
	for {
		n, err := s.svc.IndexPending(ctx, 256)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("capsa: indexing pending chunks", "error", err)
			}
			return
		}
		if n == 0 {
			return
		}
		s.logger.Info("capsa: embedded pending chunks", "count", n)
	}
}

// backfillFTS brings the stored full-text vectors to the shape the store
// writes now — after an upgrade, or after CAPSA_FTS_CONFIG changed — in
// passes until none is due or a batch fails; a failure is logged and left to
// the next start or to `capsa index`. It runs once, at the server's start,
// and needs no embeddings provider: a vector becomes due only by an upgrade
// or by a restart under another configuration, never by a write. A pass on
// a large table is a scan a tick would not want.
func (s *Server) backfillFTS(ctx context.Context) {
	total := 0
	for {
		n, err := s.svc.BackfillFTS(ctx, 256)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("capsa: backfilling full-text vectors", "error", err)
			}
			return
		}
		total += n
		if n == 0 {
			if total > 0 {
				s.logger.Info("capsa: full-text vectors brought to the current shape", "count", total)
			}
			return
		}
	}
}
