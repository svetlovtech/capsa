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
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/usage"
)

// newRoot is the root a run executes, with the cli that run closes: a test swaps it for a root of its own, to
// reach that cli.
var newRoot = newRootCmd

// cli carries the configuration and the logger, loaded once, and the service,
// opened lazily by the commands that touch the database.
type cli struct {
	cfg capsa.Config
	// envFile is the env file the configuration was read from, and the rule that chose it: `capsa config show` names it.
	envFile capsa.EnvFile
	logger  *slog.Logger
	svc     *service.Service
	// st is the store of the door CAPSA_DATABASE_URL names, kept so close can release it.
	st store.Store
}

// newRootCmd builds the root with its cli: the commands are given the one cli, and run closes it at the end.
func newRootCmd() (*cobra.Command, *cli) {
	c := &cli{}
	root := &cobra.Command{
		Use:   serverName,
		Short: "A memory and knowledge base for AI agents over PostgreSQL",
		Long: "capsa keeps OKF knowledge bundles in PostgreSQL, and serves\n" +
			"them to agents over MCP, searched by meaning and by words. An agent\n" +
			"stores while the session lives — a concept, a task or a task's note —\n" +
			"and capsa consolidates nothing.\n" +
			"Nothing is hosted but the database: the binary brings it to its schema at every start.\n",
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
			return c.load()
		},
	}
	root.AddCommand(
		newServeCmd(c), newReadyCmd(c), newDoctorCmd(c), newTokenCmd(c), newImportCmd(c), newExportCmd(c),
		newIndexCmd(c), newStatsCmd(c), newVersionCmd(), newGetCmd(c),
		newLintCmd(c), newMCPCmd(c), newHubCmd(c), newConfigCmd(c), newEvalCmd(c),
		newUserCmd(c), newInitCmd(c), newHookCmd(c),
		newBackupCmd(c), newRestoreCmd(c), newExampleCmd(c), newMigrateBasesCmd(c), newWatchCmd(c), newPluginCmd(c),
	)
	return root, c
}

// load reads the configuration. LoadConfigFrom finds the env file: the one ENV_FILE names, else .env of the
// working directory, else the default home's — each when it stands.
func (c *cli) load() error {
	cfg, envFile, err := capsa.LoadConfigFrom(os.Getenv("ENV_FILE"))
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	c.envFile = envFile
	c.logger = cfg.NewLogger()
	// The meter is made once per process; the repository is bound to it by wire.
	cfg.Meter = usage.NewMeter(nil, c.logger)
	c.cfg = cfg
	return nil
}

// service opens the service once per process: the database is brought to the
// schema here, so an import works before the server has ever started.
func (c *cli) service() (*service.Service, error) {
	if c.svc != nil {
		return c.svc, nil
	}
	if c.cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("this command opens the database: it runs where the database is (CAPSA_DATABASE_URL); with %s set, capsa mcp, capsa import and capsa export are the server's clients", serverEnv)
	}
	st, _, _, err := c.openStore(context.Background(), &c.cfg)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	svc, err := c.wire(&c.cfg, st)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	c.st, c.svc = st, svc
	return svc, nil
}

// openStore is the CLI's one door to a database: the configuration's own. Reach, the ledger and the index of the
// vector search are the door's, never a command's; a command that needs a store asks here, whatever configuration
// it stands on — the process's, a copy of it, one built by hand. The error is the door's own too, worded under the
// setting's name with no address in it: each caller words it as it does. Not through here, by writing: the backup
// and the restore hand addresses to the archive's door, which reads each database's ledger as it stands — a store
// would bring it to the schema, which a backup never does; the init opens pools for DDL on databases that are not
// the process's, and makes the schema where a store would ask for it.
func (c *cli) openStore(ctx context.Context, cfg *capsa.Config) (store.Store, postgres.Facts, capsa.ReadLedger, error) {
	return cfg.NewStore(ctx) //nolint:wrapcheck // the door's own error: NewStore has worded it under the setting's name, and no address is in it
}

// wire binds the meter to the store and builds the service over the configuration given — the process's own, or a
// copy of it an eval's arm stands on: the one way a service of the CLI is wired, so a step of it is every command's.
// The provider is the configuration's; a nil one searches by words only.
func (c *cli) wire(cfg *capsa.Config, st store.Store) (*service.Service, error) {
	provider, err := cfg.NewProvider()
	if err != nil {
		return nil, fmt.Errorf("embeddings configuration: %w", err)
	}
	cfg.Meter.Bind(st)
	return cfg.NewService(st, provider, c.logger) //nolint:wrapcheck // its one error is the reranker's, worded with the setting's name already
}

func (c *cli) close() {
	// What the meter holds is sent before the connection goes: a command's end and a server's. A server comes here
	// already stopped, and the signal that ends a server cancels its own context, so the flush takes none of it.
	_ = c.cfg.Meter.Close(context.Background())
	// Before the home's own close: a base's store is closed while the home still stands. A process that exits closed them
	// by exiting; a command run in a process that goes on left their pools open, and every connection of the server taken.
	if c.svc != nil {
		_ = c.svc.CloseBaseStores()
	}
	if c.st != nil {
		_ = c.st.Close()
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

func splitCommas(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
