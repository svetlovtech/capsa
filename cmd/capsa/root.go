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
	"github.com/svetlovtech/capsa/internal/usage"
)

// cli carries the configuration and the logger, loaded once, and the service,
// opened lazily by the commands that touch the database.
type cli struct {
	cfg    capsa.Config
	logger *slog.Logger
	svc    *service.Service
	// client is kept so close can release it.
	client *helixdb.Client
}

func newRootCmd() *cobra.Command {
	c := &cli{}
	root := &cobra.Command{
		Use:   serverName,
		Short: "A memory and knowledge base for AI agents over HelixDB",
		Long: "capsa keeps OKF knowledge bundles in HelixDB, and serves\n" +
			"them to agents over MCP, searched by meaning and by words. An agent\n" +
			"stores while the session lives — a concept, a task or a task's note —\n" +
			"and capsa consolidates nothing.\n" +
			"Nothing is hosted but the database: the binary builds the indexes of its graph at every start.\n",
		Version:       buildVersion(),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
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
		newUserCmd(c), newInitCmd(c), newHookCmd(c),
	)
	return root
}

// load reads the configuration; LoadConfig finds the env file (ENV_FILE, else .env).
func (c *cli) load(_ string) error {
	cfg, err := capsa.LoadConfig(os.Getenv("ENV_FILE"))
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	c.logger = cfg.NewLogger()
	// The meter is made once per process; the repository is bound to it by wire.
	cfg.Meter = usage.NewMeter(nil, c.logger)
	c.cfg = cfg
	return nil
}

// service opens the service once per process: the indexes are built here, so
// an import works before the server has ever started.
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
		// What NewRepo refuses is the server's own refusal; capsa doctor names the remedy.
		return nil, fmt.Errorf("configuration: %w", err)
	}
	c.cfg.Meter.Bind(repo)
	return c.cfg.NewService(repo, provider, c.logger) //nolint:wrapcheck // its one error is the reranker's, worded with the setting's name already
}

func (c *cli) close() {
	// What the meter holds is sent before the connection goes: a command's end.
	_ = c.cfg.Meter.Close(context.Background())
	if c.client != nil {
		_ = c.client.Close()
	}
}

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

// printJSON: a command's machine-readable output; diagnostics go to stderr.
func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func split(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
