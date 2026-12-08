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
	"github.com/svetlovtech/capsa/internal/helixdb"
)

// Timeouts of the server: a slow header is a stuck client, an idle keep-alive
// connection is worth keeping for a while, and the shutdown after a signal
// is bounded so a hung request cannot hold the process forever. There is no
// write timeout: an MCP response may legitimately be slow.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 10 * time.Second
	// serverWaitTimeout bounds how long `capsa serve` waits for the HelixDB
	// server to be ready: the compose file starts the two together, and a
	// server on a volume takes a moment to open its storage.
	serverWaitTimeout = 30 * time.Second
)

// newServeCmd is `capsa serve`: the indexes first, then the HTTP routes and
// the worker, until SIGINT or SIGTERM.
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

	client, err := c.cfg.NewClient()
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	defer func() { _ = client.Close() }()
	if err := waitReady(ctx, client); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	srv := capsa.NewServer(&c.cfg, nil)
	if err := srv.Start(ctx, client, c.logger); err != nil {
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
	// The line of the console's rule — the console and the login answer a
	// loopback peer alone — is Start's, read before this one.
	c.logger.InfoContext(ctx, "capsa: listening", "addr", c.cfg.HTTPAddr, "version", buildVersion(), "mcp", "/mcp", "admin", "/api/admin")
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	<-shutdownDone
	<-workerDone
	c.logger.InfoContext(ctx, "capsa: stopped")
	return nil
}

// waitReady waits for the HelixDB server to answer ready, for at most
// serverWaitTimeout; a server that is ready at once costs one request. The
// server's own words are not echoed: its address may carry a password.
func waitReady(ctx context.Context, client *helixdb.Client) error {
	deadline := time.Now().Add(serverWaitTimeout)
	for {
		h, err := client.Reach(ctx)
		if err == nil && h.Ready && h.Storage == "open" {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return errors.New("the HelixDB server did not answer in " + serverWaitTimeout.String() + ": check CAPSA_HELIX_URL and that the server runs")
			}
			return errors.New("the HelixDB server is not ready in " + serverWaitTimeout.String() + ": read its /v2/diagnostics")
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("serve: %w", ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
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

// readinessURL is the URL of the probe: the one READINESS_ADDR names, else
// /readyz of addr. Only an http(s) URL of the loopback is taken.
func readinessURL(addr string) (string, error) {
	if probe := os.Getenv(readinessAddrEnv); probe != "" {
		addr = probe
	} else {
		addr = loopbackReadyURL(addr)
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "", fmt.Errorf("invalid readiness address: %w", err)
	}
	if err := loopbackHTTP(u); err != nil {
		return "", err
	}
	return addr, nil
}

// loopbackReadyURL is /readyz of the configured listen address, a host:port:
// the default port when none is configured, and the loopback host for a
// wildcard bind (":8116").
func loopbackReadyURL(addr string) string {
	if addr == "" {
		addr = loopbackHost + ":8116"
	}
	if _, port, err := net.SplitHostPort(addr); err == nil && strings.HasPrefix(addr, ":") {
		addr = loopbackHost + ":" + port
	}
	return "http://" + addr + "/readyz"
}

// loopbackHTTP refuses a readiness address that is not http(s), or does not
// target the loopback.
func loopbackHTTP(u *url.URL) error {
	if u.Scheme != httpScheme && u.Scheme != "https" {
		return fmt.Errorf("readiness address must use http or https scheme: %s", u.Scheme)
	}
	if host := u.Hostname(); host != "localhost" && host != loopbackHost && host != "::1" {
		return fmt.Errorf("readiness address must target localhost: %s", host)
	}
	return nil
}

// readinessCheck probes /readyz of the server on addr, a host:port; a URL in
// READINESS_ADDR replaces it. Only a loopback address is probed: a wildcard
// bind (":8116") is reached on 127.0.0.1.
func readinessCheck(addr string) error {
	target, err := readinessURL(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, http.NoBody)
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
