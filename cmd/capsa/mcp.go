package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/mcp"
)

const (
	tokenEnv  = "CAPSA_TOKEN"
	serverEnv = "CAPSA_SERVER_URL"
)

// newMCPCmd is `capsa mcp`: the bridge of a server — the stdio binding of this
// process, carried to the /mcp of the server CAPSA_SERVER_URL names, as the one
// token in CAPSA_TOKEN. The command opens no database: where the database is,
// the server runs.
func newMCPCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   mcpCommand,
		Short: "Carry stdio MCP to a server's /mcp (CAPSA_SERVER_URL, CAPSA_TOKEN)",
		Long: "capsa mcp is the bridge of the server CAPSA_SERVER_URL names: it speaks MCP over stdin and\n" +
			"stdout (newline-delimited JSON-RPC), carried to that server's /mcp as the token in CAPSA_TOKEN —\n" +
			"mint one where the server runs with `capsa token create --name agent --scopes read,write`. Only\n" +
			"the protocol reaches stdout; diagnostics go to stderr. It ends when the client closes the stream.\n" +
			"The commands that open the database (`capsa serve`, `doctor`, `import`) run where the database is.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runMCP(c)
		},
		// The env files are read first: a server named in one is named, as for every command. With none
		// named the answer is the bridge's own — nothing named at all and a database named alike —
		// before stdin is read.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			err := c.load(cmd.Name())
			if strings.TrimSpace(os.Getenv(serverEnv)) == "" {
				return usagef("%s is required: capsa mcp is the bridge of a server — its stdio carried to that server's /mcp, as the token in %s; mint one with `capsa token create --name agent --scopes read,write` and set both where the bridge reads them: the process's environment, or an env file", serverEnv, tokenEnv)
			}
			return err
		},
	}
}

func runMCP(c *cli) error {
	if err := c.cfg.OneDoor(); err != nil {
		return usagef("%s", err)
	}
	plain := strings.TrimSpace(os.Getenv(tokenEnv))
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
