package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/database"
)

// Timeouts of the server: a slow header is a stuck client, an idle keep-alive
// connection is worth keeping for a while, and the shutdown after a signal
// is bounded so a hung request cannot hold the process forever. There is no
// write timeout: an MCP response may legitimately be slow.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 10 * time.Second
)

// newServeCmd is `capsa serve`: migrations first, then the HTTP routes and
// the indexing worker, until SIGINT or SIGTERM.
func newServeCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the server (MCP at /mcp, admin API at /api/admin)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serve(cmd.Context(), c)
		},
	}
}

func serve(parent context.Context, c *cli) error {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.OpenWithVector(ctx, c.cfg.DatabaseURL, c.cfg.VectorEFSearch)
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	defer pool.Close()
	if err := database.MigrateUp(ctx, c.cfg.DatabaseURL, c.logger); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	srv := capsa.NewServer(&c.cfg, nil)
	if err := srv.Start(ctx, pool, c.logger); err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	// The worker owns its exit (ctx); the server is shut down from outside.
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		_ = srv.RunWorker(ctx)
	}()
	httpSrv := &http.Server{
		Addr:              c.cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		// The shutdown outlives the cancelled start-up context.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()
	c.logger.InfoContext(ctx, "capsa: listening", "addr", c.cfg.HTTPAddr, "version", version, "mcp", "/mcp", "admin", "/api/admin")
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	<-shutdownDone
	<-workerDone
	c.logger.InfoContext(ctx, "capsa: stopped")
	return nil
}

// newReadyCmd is `capsa ready`: probe /readyz of a running server and exit
// with its answer — the container healthcheck.
func newReadyCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "ready",
		Short: "Probe /readyz of a running server and exit",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := readinessCheck(c.cfg.HTTPAddr); err != nil {
				return fmt.Errorf("ready: %w", err)
			}
			fmt.Println("ok")
			return nil
		},
	}
}

// readinessAddrEnv names a full URL to probe instead of the configured
// listen address (a container's healthcheck probing another container).
const readinessAddrEnv = "READINESS_ADDR"

// readinessCheck probes /readyz of the server on addr, a host:port; a URL in
// READINESS_ADDR replaces it. Only a loopback address is probed: a wildcard
// bind (":8116") is reached on 127.0.0.1.
func readinessCheck(addr string) error {
	if probe := os.Getenv(readinessAddrEnv); probe != "" {
		addr = probe
	} else {
		if addr == "" {
			addr = "127.0.0.1:8116"
		}
		if _, port, err := net.SplitHostPort(addr); err == nil && strings.HasPrefix(addr, ":") {
			addr = "127.0.0.1:" + port
		}
		addr = "http://" + addr + "/readyz"
	}
	u, err := url.Parse(addr)
	if err != nil {
		return fmt.Errorf("invalid readiness address: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("readiness address must use http or https scheme: %s", u.Scheme)
	}
	if host := u.Hostname(); host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return fmt.Errorf("readiness address must target localhost: %s", host)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, addr, http.NoBody)
	if err != nil {
		return fmt.Errorf("readiness request: %w", err)
	}
	resp, err := client.Do(req) // #nosec G107 -- the URL is restricted to http(s) and loopback above
	if err != nil {
		return fmt.Errorf("readiness probe: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness check failed: status %d", resp.StatusCode)
	}
	return nil
}
