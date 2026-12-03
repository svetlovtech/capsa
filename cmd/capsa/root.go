package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/database"
	"github.com/svetlovtech/capsa/internal/service"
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
		Long: "capsa keeps OKF knowledge bundles in PostgreSQL with pgvector and serves them to\n" +
			"agents over MCP, searched by meaning and by words and consolidated by the agent.\n" +
			"Encryption is optional and off by default. Nothing is hosted but the database:\n" +
			"the binary creates and migrates its own schema.",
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
			return c.load()
		},
		PersistentPostRun: func(_ *cobra.Command, _ []string) {
			c.close()
		},
	}
	root.AddCommand(
		newServeCmd(c), newReadyCmd(c), newDoctorCmd(c), newTokenCmd(c), newImportCmd(c), newExportCmd(c),
		newIndexCmd(c), newStatsCmd(c), newKeygenCmd(), newVersionCmd(), newEncryptCmd(c), newDecryptCmd(c),
		newLintCmd(c), newMCPCmd(c), newConfigCmd(c),
	)
	return root
}

// load reads the configuration and builds the logger. ENV_FILE names the env
// file; .env in the working directory otherwise, when it exists.
func (c *cli) load() error {
	cfg, err := capsa.LoadConfig(os.Getenv("ENV_FILE"))
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	c.cfg, c.logger = cfg, cfg.NewLogger()
	return nil
}

// service opens the database, applies the migrations (so an import works
// before the server has ever started) and wires the service with the
// configured embeddings provider. It is opened once per process.
func (c *cli) service() (*service.Service, error) {
	if c.svc != nil {
		return c.svc, nil
	}
	ctx := context.Background()
	pool, err := database.OpenWithVector(ctx, c.cfg.DatabaseURL, c.cfg.VectorEFSearch)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	svc, err := c.wire(ctx, pool)
	if err != nil {
		pool.Close()
		return nil, err
	}
	c.pool, c.svc = pool, svc
	return svc, nil
}

func (c *cli) wire(ctx context.Context, pool *pgxpool.Pool) (*service.Service, error) {
	if err := database.MigrateUp(ctx, c.cfg.DatabaseURL, c.logger); err != nil {
		return nil, fmt.Errorf("migrate the database: %w", err)
	}
	provider, err := c.cfg.NewProvider()
	if err != nil {
		return nil, fmt.Errorf("embeddings configuration: %w", err)
	}
	repo, err := c.cfg.NewRepo(ctx, pool)
	if err != nil {
		return nil, fmt.Errorf("content key configuration: %w", err)
	}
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
