package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/service"
)

// cli carries what every command needs: the configuration and the logger,
// loaded once before the command runs, and the service, opened lazily by the
// commands that touch the database.
type cli struct {
	cfg    capsa.Config
	logger *slog.Logger
	svc    *service.Service
	// client is the connection to the HelixDB server of the lazily opened
	// service.
	client *helixdb.Client
}

// newRootCmd builds the command tree.
func newRootCmd() *cobra.Command {
	c := &cli{}
	root := &cobra.Command{
		Use:   "capsa",
		Short: "A memory and knowledge base for AI agents over HelixDB",
		Long: "capsa keeps OKF knowledge bundles in HelixDB, and serves\n" +
			"them to agents over MCP, searched by meaning and by words and consolidated by the agent.\n" +
			"Nothing is hosted but the database: the binary builds the indexes of its graph at every start.\n" +
			"It stores plaintext.",
		Version:       buildVersion(),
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
		newIndexCmd(c), newStatsCmd(c), newVersionCmd(),
		newLintCmd(c), newMCPCmd(c), newConfigCmd(c), newEvalCmd(c),
		newLintCmd(c), newMCPCmd(c), newConfigCmd(c), newUserCmd(c),
	)
	return root
}

// load reads the configuration and builds the logger. ENV_FILE names the env
// file; .env in the working directory otherwise, when it exists.
func (c *cli) load(_ string) error {
	cfg, err := capsa.LoadConfig(os.Getenv("ENV_FILE"))
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	c.cfg, c.logger = cfg, cfg.NewLogger()
	return nil
}

// service opens the connection to the HelixDB server, builds the indexes of
// the graph that are missing (so an import works before the server has ever
// started) and wires the service with the configured embeddings provider.
// It is opened once per process.
func (c *cli) service() (*service.Service, error) {
	if c.svc != nil {
		return c.svc, nil
	}
	ctx := context.Background()
	client, err := c.cfg.NewClient()
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	svc, err := c.wire(ctx, client)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	c.client, c.svc = client, svc
	return svc, nil
}

func (c *cli) wire(ctx context.Context, client *helixdb.Client) (*service.Service, error) {
	provider, err := c.cfg.NewProvider()
	if err != nil {
		return nil, fmt.Errorf("embeddings configuration: %w", err)
	}
	repo, err := c.cfg.NewRepo(ctx, client)
	if err != nil {
		// What NewRepo refuses is the server's to refuse — an index that
		// exists with another definition, a build the server blocks — and
		// the error is the doctor's own.
		return nil, fmt.Errorf("configuration: %w", err)
	}
	return c.cfg.NewService(repo, provider, c.logger) //nolint:wrapcheck // its one error is the reranker's, worded with the setting's name already
}

// close releases the connection of a lazily opened service.
func (c *cli) close() {
	if c.client != nil {
		_ = c.client.Close()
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
			fmt.Println(buildVersion())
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
