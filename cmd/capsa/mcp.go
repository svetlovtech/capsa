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

// door is the door of a command that walks through a server — `capsa mcp`, `capsa import` and
// `capsa export`. It is decided by the first source that names a server: the process's environment,
// read before any file, else the env file the load reads (throughDoor).
type door struct {
	// token is what the command goes as: the environment's when the environment named the server,
	// else the one the load read.
	token string
	// environment: the process's environment named the server. Its server and token are the
	// command's, and no file overrides them.
	environment bool
}

// throughDoor reads the door for a command that walks through a server — one function for the
// three, `capsa mcp`, `capsa import` and `capsa export` — and load reads the files after it. The
// environment's server makes the command the server's client with the environment's server and
// token, whatever a file names: a database an env file names is no second door — the home's, the
// one ENV_FILE names, a .env alike: a file is the server's own configuration on this machine. A
// database the environment names is the other door, and a file's empty value may still un-name it.
// No server in the environment and one in a file: the server's client with the file's. No server
// anywhere: the configuration as it stands loaded — `capsa mcp` is refused without one, the import
// and the export open the database.
//
// Afterwards CAPSA_SERVER_URL of the configuration names the server to walk through, and OneDoor
// is the command's last check.
func (c *cli) throughDoor(load func() error) (door, error) {
	server := strings.TrimSpace(os.Getenv(serverEnv))
	database := strings.TrimSpace(os.Getenv(databaseEnv))
	d := door{
		token:       strings.TrimSpace(os.Getenv(tokenEnv)),
		environment: server != "",
	}
	err := load()
	if err != nil || !d.environment {
		// The token as the load left it: the file's, or the environment's when no file names one.
		d.token = strings.TrimSpace(os.Getenv(tokenEnv))
		return d, err
	}
	if database == "" {
		c.cfg.DatabaseURL = "" // the command opens none
	}
	c.cfg.ServerURL = server
	if err := c.cfg.Validate(); err != nil {
		return d, fmt.Errorf("configuration: %w", err)
	}
	return d, nil
}

// newMCPCmd is `capsa mcp`: the bridge of a server — the stdio binding of this
// process, carried to the /mcp of the server CAPSA_SERVER_URL names, as the one
// token in CAPSA_TOKEN. The command opens no database: where the database is,
// the server runs.
func newMCPCmd(c *cli) *cobra.Command {
	var plan door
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
		// The door is read as `capsa import` and `capsa export` read it (throughDoor): the environment
		// before any file. With no server named anywhere the answer is the bridge's own — nothing named
		// at all and a database named alike — before stdin is read.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			var err error
			plan, err = c.throughDoor(func() error { return c.load(cmd.Name()) })
			if !plan.environment && c.cfg.ServerURL == "" {
				return usagef("%s is required: capsa mcp is the bridge of a server — its stdio carried to that server's /mcp, as the token in %s; mint one with `capsa token create --name agent --scopes read,write` and set both where the bridge reads them: the process's environment, or an env file", serverEnv, tokenEnv)
			}
			return err
		},
	}
}

func runMCP(c *cli, plan door) error {
	if err := c.cfg.OneDoor(); err != nil {
		return usagef("%s", err)
	}
	// The token follows the server: the environment's when the environment named it, else the file's.
	if plan.token == "" {
		return usagef("%s is required: mint a token with `capsa token create --name agent --scopes read,write` and set it where the bridge reads it: the process's environment, or an env file", tokenEnv)
	}
	return runBridge(c, plan.token)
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
