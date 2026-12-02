package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/database"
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

	pool, err := database.Open(ctx, c.cfg.DatabaseURL)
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
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No write timeout: an MCP response may legitimately be slow.
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		// The shutdown outlives the cancelled start-up context.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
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
