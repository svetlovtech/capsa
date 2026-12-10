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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// Timeouts of the HTTP server. There is no write timeout: an MCP response may
// be slow. The shutdown is bounded, so a hung request cannot hold the process.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 10 * time.Second
	// serverWaitTimeout bounds the wait for the HelixDB server: the compose file
	// starts the two together, and a server on a volume takes a moment to open.
	serverWaitTimeout = 30 * time.Second
)

// newServeCmd is `capsa serve`, until SIGINT or SIGTERM.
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

	srv := capsa.NewServer(&c.cfg, nil)
	if c.cfg.DatabaseURL != "" {
		st, facts, readLedger, err := waitStore(ctx, &c.cfg)
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		// Deferred before the meter's close below, so the meter's runs first: the server's shutdown sends
		// what the meter holds. The context is cancelled by the very signal that ends the server, so the
		// last flush does not follow it.
		defer func() { _ = st.Close() }()
		srv.DatabaseFrom(facts, readLedger)
		if err := srv.StartStore(ctx, st, c.logger); err != nil {
			return fmt.Errorf("serve: %w", err)
		}
	} else {
		client, err := c.cfg.NewClient()
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		defer func() { _ = client.Close() }()
		if err := waitReady(ctx, client); err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		if err := srv.Start(ctx, client, c.logger); err != nil {
			return fmt.Errorf("serve: %w", err)
		}
	}
	// Deferred after the store's close, so it runs first: the server's shutdown sends what the meter holds. The
	// context is cancelled by the very signal that ends the server, so the last flush does not follow it.
	defer func() { _ = c.cfg.Meter.Close(context.WithoutCancel(ctx)) }()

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
	c.logger.InfoContext(ctx, "capsa: listening", "addr", c.cfg.HTTPAddr, "version", buildVersion(), "mcp", "/mcp", "admin", "/api/admin")
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	<-shutdownDone
	<-workerDone
	c.logger.InfoContext(ctx, "capsa: stopped")
	return nil
}

// waitReady waits for the HelixDB server to answer ready. Its own words are
// not echoed: its address may carry a password.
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

// waitStore opens the store the compose way waits for: a database on a volume
// takes a moment to open, so the door is asked again until the server answers.
// Its words are the door's own; none carries the address.
func waitStore(ctx context.Context, cfg *capsa.Config) (store.Store, postgres.Facts, capsa.ReadLedger, error) {
	deadline := time.Now().Add(serverWaitTimeout)
	for {
		st, facts, read, err := cfg.NewStore(ctx)
		if err == nil {
			return st, facts, read, nil
		}
		if ctx.Err() != nil {
			return nil, postgres.Facts{}, nil, fmt.Errorf("serve: %w", ctx.Err())
		}
		if time.Now().After(deadline) {
			//nolint:wrapcheck // the door's own error: NewStore has worded it under the setting's name, and no address is in it
			return nil, postgres.Facts{}, nil, err
		}
		select {
		case <-ctx.Done():
			return nil, postgres.Facts{}, nil, fmt.Errorf("serve: %w", ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// newReadyCmd is `capsa ready`: the container's healthcheck.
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

// readinessAddrEnv names a URL to probe instead of the listen address.
const readinessAddrEnv = "READINESS_ADDR"

// readinessURL: the URL READINESS_ADDR names, else /readyz; loopback only.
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
	// A port out of range is refused here: the transport's own word for it would be a class, and the address is not
	// quoted.
	if p := u.Port(); p != "" {
		if _, err := strconv.ParseUint(p, 10, 16); err != nil {
			return "", errors.New("readiness address has an invalid port")
		}
	}
	return addr, nil
}

// loopbackReadyURL is /readyz of a listen address; a wildcard bind is the loopback.
func loopbackReadyURL(addr string) string {
	if addr == "" {
		addr = loopbackHost + ":8116"
	}
	if _, port, err := net.SplitHostPort(addr); err == nil && strings.HasPrefix(addr, ":") {
		addr = loopbackHost + ":" + port
	}
	return "http://" + addr + "/readyz"
}

func loopbackHTTP(u *url.URL) error {
	if u.Scheme != httpScheme && u.Scheme != "https" {
		return fmt.Errorf("readiness address must use http or https scheme: %s", u.Scheme)
	}
	if host := u.Hostname(); host != "localhost" && host != loopbackHost && host != "::1" {
		return fmt.Errorf("readiness address must target localhost: %s", host)
	}
	return nil
}

// noRedirect makes a 3xx a failure like any other: the probe reaches the server named and no other.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// classError is an exchange that did not complete as its class alone. Error says the class: Go's own error carries
// the address whole, and READINESS_ADDR may hold a path, a query or a user name. Unwrap keeps the cause, so errors.Is
// and errors.As answer of the failure as they did before the class was named.
type classError struct {
	class string
	err   error
}

func (e *classError) Error() string { return e.class }

func (e *classError) Unwrap() error { return e.err }

// probeClass names the class of an exchange that did not complete. A call that ran out of its time is a timeout.
func probeClass(err error) error {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &classError{class: "timeout", err: err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &classError{class: "timeout", err: err}
	}
	return &classError{class: "transport error", err: err}
}

func readinessCheck(addr string) error {
	target, err := readinessURL(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: noRedirect}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("readiness request: %w", err)
	}
	resp, err := client.Do(req) // #nosec G107 -- the URL is restricted to http(s) and loopback above
	if err != nil {
		return fmt.Errorf("readiness probe: %w", probeClass(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness check failed: status %d", resp.StatusCode)
	}
	return nil
}
