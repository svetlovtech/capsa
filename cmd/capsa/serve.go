package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// Timeouts of the HTTP server. There is no write timeout: an MCP response may
// be slow. The shutdown is bounded, so a hung request cannot hold the process.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 10 * time.Second
	// serverWaitTimeout bounds the wait for the database: the compose file
	// starts the two together, and a server on a volume takes a moment to open.
	serverWaitTimeout = 30 * time.Second
)

// newServeCmd is `capsa serve`, until SIGINT or SIGTERM; `start` and `stop` are its subcommands.
func newServeCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the server (MCP at /mcp, admin API at /api/admin)",
		Args:  cobra.NoArgs,
		// The configuration is read here, not by the root: a server `capsa serve start` started writes to
		// the home's log, bounded, where one at a terminal writes to the terminal.
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			if err := c.load(); err != nil {
				return err
			}
			return c.toServeLog(os.Getenv(serveDetachEnv))
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serve(cmd.Context(), c)
		},
	}
	cmd.AddCommand(newServeStartCmd(c), newServeStopCmd(c))
	return cmd
}

// newHTTPServer builds the http.Server the command serves. The server's own
// errors — a panic in a handler among them, which net/http recovers per
// connection — go through the command's slog logger at the error level, not
// to the standard logger on stderr; no other field of the server moves.
func newHTTPServer(c *cli, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              c.cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(c.logger.Handler(), slog.LevelError),
	}
}

func serve(parent context.Context, c *cli) error {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := capsa.NewServer(&c.cfg, nil)
	st, facts, readLedger, err := waitStore(ctx, c)
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	c.st = st
	srv.DatabaseFrom(facts, readLedger)
	if err := srv.Start(ctx, st, c.logger); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	// Where the chunks' text goes is said before the worker's first pass can send any.
	logEmbeddings(ctx, c.logger, &c.cfg)

	// The worker owns its exit (ctx); the server is shut down from outside.
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		_ = srv.RunWorker(ctx)
	}()
	httpSrv := newHTTPServer(c, srv.Handler())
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
	// Before the home's own close below: a base's store is closed while the home still stands.
	if err := srv.CloseBaseStores(); err != nil {
		c.logger.WarnContext(ctx, "capsa: a base's database is closed with an error", "error", err)
	}
	c.logger.InfoContext(ctx, "capsa: stopped")
	return nil
}

// waitStore opens the store, the compose way's wait: a database on a volume
// takes a moment to open, so the door is asked again until the server answers.
// Its words are the door's own; none carries the address.
func waitStore(ctx context.Context, c *cli) (store.Store, postgres.Facts, capsa.ReadLedger, error) {
	deadline := time.Now().Add(serverWaitTimeout)
	for {
		st, facts, read, err := c.openStore(ctx, &c.cfg)
		if err == nil {
			return st, facts, read, nil
		}
		if ctx.Err() != nil {
			return nil, postgres.Facts{}, nil, fmt.Errorf("serve: %w", ctx.Err())
		}
		if time.Now().After(deadline) {
			// the door's own error: NewStore has worded it under the setting's name, and no address is in it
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
