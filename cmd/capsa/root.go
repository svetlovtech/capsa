package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/database"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// cli carries what every command needs: the configuration and the logger,
// loaded once before the command runs, and the service, opened lazily by the
// commands that touch the database.
type cli struct {
	cfg    capsa.Config
	logger *slog.Logger
	svc    *service.Service
	pool   *pgxpool.Pool
}

// newRootCmd builds the command tree.
func newRootCmd() *cobra.Command {
	c := &cli{}
	root := &cobra.Command{
		Use:   "capsa",
		Short: "A memory and knowledge base for AI agents over PostgreSQL",
		Long: "capsa keeps OKF knowledge bundles in PostgreSQL with pgvector and pg_search, and serves\n" +
			"them to agents over MCP, searched by meaning and by words and consolidated by the agent.\n" +
			"Nothing is hosted but the database: the binary creates and migrates its own schema.\n" +
			"It stores plaintext. A database that capsa 0.1.0 sealed is opened by `capsa decrypt`.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// `capsa` alone: help, without needing a database.
			return cmd.Help()
		},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Parent() == nil {
				return nil // the root itself only prints help
			}
			return c.load(cmd.Name())
		},
		PersistentPostRun: func(_ *cobra.Command, _ []string) {
			c.close()
		},
	}
	root.AddCommand(
		newServeCmd(c), newReadyCmd(c), newDoctorCmd(c), newTokenCmd(c), newImportCmd(c), newExportCmd(c),
		newIndexCmd(c), newStatsCmd(c), newVersionCmd(), newDecryptCmd(c),
		newLintCmd(c), newMCPCmd(c), newConfigCmd(c),
	)
	return root
}

// load reads the configuration and builds the logger. ENV_FILE names the env
// file; .env in the working directory otherwise, when it exists. A content
// key in the environment stops every command but decrypt — the one command
// that reads it — with the way out in the message: capsa stores plaintext,
// and no setting of the server takes a key any more.
func (c *cli) load(name string) error {
	cfg, err := capsa.LoadConfig(os.Getenv("ENV_FILE"))
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	c.cfg, c.logger = cfg, cfg.NewLogger()
	// LoadConfig has read the env file into the environment, so a key there
	// is seen here like an exported one.
	if name != "decrypt" && contentKeyConfigured() {
		return errContentKeySet
	}
	return nil
}

// errContentKeySet refuses a command run with a content key configured.
var errContentKeySet = errors.New(contentKeyEnvName + " is set: capsa stores plaintext and seals nothing, and the key is no longer a setting. " +
	"To leave a database that capsa 0.1.0 sealed, run `capsa decrypt --yes` with the key that sealed it — the one command that reads the key — " +
	"then remove " + contentKeyEnvName + " and " + contentKeyFileEnvName + " from the environment and run this command again")

// service opens the database, applies the migrations (so an import works
// before the server has ever started) and wires the service with the
// configured embeddings provider. It is opened once per process.
func (c *cli) service() (*service.Service, error) {
	return c.openService(nil)
}

// openService is service with the repository's key: nil for every command —
// capsa stores plaintext — and the key that sealed a 0.1.0 database for
// `capsa decrypt` alone.
func (c *cli) openService(box *store.Box) (*service.Service, error) {
	if c.svc != nil {
		return c.svc, nil
	}
	ctx := context.Background()
	pool, err := database.OpenWithVector(ctx, c.cfg.DatabaseURL, c.cfg.VectorEFSearch)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	svc, err := c.wire(ctx, pool, box)
	if err != nil {
		pool.Close()
		return nil, err
	}
	c.pool, c.svc = pool, svc
	return svc, nil
}

func (c *cli) wire(ctx context.Context, pool *pgxpool.Pool, box *store.Box) (*service.Service, error) {
	if err := database.MigrateUp(ctx, c.cfg.DatabaseURL, c.logger); err != nil {
		return nil, fmt.Errorf("migrate the database: %w", err)
	}
	provider, err := c.cfg.NewProvider()
	if err != nil {
		return nil, fmt.Errorf("embeddings configuration: %w", err)
	}
	repo, err := c.cfg.NewRepo(ctx, pool)
	if err != nil {
		// What NewRepo refuses is the database's to refuse — the pg_search
		// extension, the word search's — and the error is the doctor's own.
		return nil, fmt.Errorf("configuration: %w", err)
	}
	repo.SetBox(box)
	return c.cfg.NewService(repo, provider, c.logger) //nolint:wrapcheck // its one error is the reranker's, worded with the setting's name already
}

// close releases the database of a lazily opened service.
func (c *cli) close() {
	if c.pool != nil {
		c.pool.Close()
	}
}

// newVersionCmd is `capsa version`.
func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return nil // no configuration needed
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			fmt.Println(version)
			return nil
		},
	}
}

// printJSON writes v to stdout as indented JSON: the machine-readable output
// of every command. Diagnostics go to stderr through the logger.
func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// split breaks a comma-separated list, dropping blanks: `--scopes read, write`
// is ["read", "write"].
func split(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
