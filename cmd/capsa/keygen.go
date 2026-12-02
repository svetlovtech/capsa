package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// newKeygenCmd is `capsa keygen`: print a fresh content key. A key is made
// deliberately, never at a first start: one that was generated and then lost
// takes the database with it. It needs no configuration.
func newKeygenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "keygen",
		Short: "Print a fresh content key (CAPSA_CONTENT_KEY)",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return nil // no database needed
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			key := make([]byte, 32)
			if _, err := rand.Read(key); err != nil {
				return fmt.Errorf("keygen: %w", err)
			}
			printJSON(map[string]any{
				"CAPSA_CONTENT_KEY": base64.StdEncoding.EncodeToString(key),
				"note": "keep it in a password manager before anything is sealed with it: a lost key is a lost database. " +
					"CAPSA_CONTENT_KEY_FILE pointing at a chmod 600 file is preferred over the variable.",
			})
			return nil
		},
	}
}

// readinessCheck probes /readyz of the server on addr. Only a loopback
// address is probed: a wildcard bind (":8116") is reached on 127.0.0.1.
func readinessCheck(addr string) error {
	if probe := os.Getenv("READINESS_ADDR"); probe != "" {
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

// printJSON writes v to stdout as indented JSON: the machine-readable output
// of every command. Diagnostics go to stderr through the logger.
func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// split breaks a comma-separated list, dropping blanks.
func split(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
