package main

import (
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

// newMCPCmd is `capsa mcp`: the MCP server over stdio, for a client that runs
// a command instead of reaching a URL, as the one token in CAPSA_TOKEN: the
// server never runs with more rights than a token grants.
func newMCPCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   mcpCommand,
		Short: "Run the MCP server over stdio (the token from CAPSA_TOKEN)",
		Long: "capsa mcp speaks MCP over stdin and stdout (newline-delimited JSON-RPC) with the same tools\n" +
			"as /mcp, made as the token in CAPSA_TOKEN — mint one with\n" +
			"`capsa token create --name agent --scopes read,write`. Only the protocol reaches stdout;\n" +
			"diagnostics go to stderr. It ends when the client closes the stream.\n" +
			"With CAPSA_SERVER_URL set and no database, it is the bridge: the same stdio carried to that\n" +
			"server's /mcp — the server runs elsewhere, on Linux.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runMCP(cmd, c)
		},
	}
}

func runMCP(cmd *cobra.Command, c *cli) error {
	plain := strings.TrimSpace(os.Getenv(tokenEnv))
	if plain == "" {
		return usagef("%s is required: mint a token with `capsa token create --name agent --scopes read,write` and set it in this process's environment", tokenEnv)
	}
	if err := c.cfg.OneDoor(); err != nil {
		return usagef("%s", err)
	}
	if c.cfg.ServerURL != "" {
		return runBridge(cmd, c, plain)
	}
	svc, err := c.service()
	if err != nil {
		return err
	}
	tok, err := svc.Authenticate(cmd.Context(), plain)
	if err != nil {
		// The error carries the reason, never the token.
		return fmt.Errorf("mcp: %s is not an active token: %w", tokenEnv, err)
	}
	instructions, err := c.cfg.InstructionsText()
	if err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	srv := mcp.New(svc, mcp.Options{
		Version: buildVersion(), Instructions: instructions, MaxResultBytes: c.cfg.MaxResultBytes, Groups: c.cfg.Tools, Logger: c.logger,
	})
	// A signal ends the server cleanly; the client's exit ends it too.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.ServeStdio(ctx, tok); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	return nil
}

// runBridge is `capsa mcp` on a machine that reaches a server alone: the stdio binding on this
// process's streams, carried to the server CAPSA_SERVER_URL names as the token in CAPSA_TOKEN.
func runBridge(cmd *cobra.Command, c *cli, plain string) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcp.Bridge(ctx, os.Stdin, os.Stdout, mcp.BridgeOptions{
		ServerURL: c.cfg.ServerURL, Token: plain, Logger: c.logger,
	}); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	return nil
}
