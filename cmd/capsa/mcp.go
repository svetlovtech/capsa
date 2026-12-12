package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	capsa "github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/mcp"
)

const (
	tokenEnv  = "CAPSA_TOKEN"
	serverEnv = "CAPSA_SERVER_URL"
)

// bridgePlan is what `capsa mcp` runs on. The door is decided by the first
// source that names a server: the process's environment, read before any file,
// else the env file the load reads.
type bridgePlan struct {
	server, token string
	// environment: the process's environment named the server. Its server and
	// token are the bridge's, and no file overrides them.
	environment bool
}

// newMCPCmd is `capsa mcp`: the bridge of a server — the stdio binding of this
// process, carried to the /mcp of the server CAPSA_SERVER_URL names, as the one
// token in CAPSA_TOKEN. The command opens no database: where the database is,
// the server runs.
func newMCPCmd(c *cli) *cobra.Command {
	var plan bridgePlan
	return &cobra.Command{
		Use:   mcpCommand,
		Short: "Carry stdio MCP to a server's /mcp (CAPSA_SERVER_URL, CAPSA_TOKEN)",
		Long: "capsa mcp is the bridge of the server CAPSA_SERVER_URL names: it speaks MCP over stdin and\n" +
			"stdout (newline-delimited JSON-RPC), carried to that server's /mcp as the token in CAPSA_TOKEN —\n" +
			"mint one where the server runs with `capsa token create --name agent --scopes read,write`. The\n" +
			"server is read from the process's environment first, else from an env file, with the token beside\n" +
			"it. Only the protocol reaches stdout; diagnostics go to stderr. It ends when the client closes\n" +
			"the stream. The commands that open the database (`capsa serve`, `doctor`, `import`) run where\n" +
			"the database is. CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE of the environment go along, as\n" +
			"the headers of who is working.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runMCP(c, plan)
		},
		// The env files are read after the environment: a server named in one is named, as for every
		// command. With none named the answer is the bridge's own — nothing named at all and a database
		// named alike — before stdin is read.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			plan = bridgePlan{
				server: strings.TrimSpace(os.Getenv(serverEnv)),
				token:  strings.TrimSpace(os.Getenv(tokenEnv)),
			}
			plan.environment = plan.server != ""
			database := strings.TrimSpace(os.Getenv(databaseEnv))
			err := c.load(cmd.Name())
			if !plan.environment {
				if strings.TrimSpace(os.Getenv(serverEnv)) == "" {
					return usagef("%s is required: capsa mcp is the bridge of a server — its stdio carried to that server's /mcp, as the token in %s; mint one with `capsa token create --name agent --scopes read,write` and set both where the bridge reads them: the process's environment, or an env file", serverEnv, tokenEnv)
				}
				return err
			}
			if err != nil {
				return err
			}
			// The environment named the server: its two values are the bridge's, whatever a file says.
			// A database the home's env file names is no second door — that file is the server's own
			// configuration on this machine. One the environment names, or a file that wins over it
			// (the one ENV_FILE names, or .env of the working directory), is the other door.
			c.cfg.ServerURL = plan.server
			if database == "" && c.envFile.Rule == capsa.EnvHome {
				c.cfg.DatabaseURL = "" // the bridge opens none
			}
			if err := c.cfg.Validate(); err != nil {
				return fmt.Errorf("configuration: %w", err)
			}
			return nil
		},
	}
}

func runMCP(c *cli, plan bridgePlan) error {
	if err := c.cfg.OneDoor(); err != nil {
		return usagef("%s", err)
	}
	plain := strings.TrimSpace(os.Getenv(tokenEnv))
	if plan.environment {
		plain = plan.token
	}
	if plain == "" {
		return usagef("%s is required: mint a token with `capsa token create --name agent --scopes read,write` and set it where the bridge reads it: the process's environment, or an env file", tokenEnv)
	}
	return runBridge(c, plain)
}

// runBridge carries the stdio binding on this process's streams to the server
// CAPSA_SERVER_URL names, as the token in CAPSA_TOKEN.
func runBridge(c *cli, plain string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcp.Bridge(ctx, os.Stdin, os.Stdout, mcp.BridgeOptions{
		ServerURL: c.cfg.ServerURL, Token: plain, Logger: c.logger,
	}); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	return nil
}
