// Command capsa is an encrypted memory and knowledge base for AI agents: OKF
// v0.3 bundles in PostgreSQL + pgvector, semantic search over MCP (/mcp), an
// admin API (/api/admin), bearer tokens with scopes, audit and query logs.
// Nothing is hosted but the database: the binary carries its schema.
//
// Settings come from the environment or an env file (CAPSA_*); see
// .env.example. CAPSA_DATABASE_URL points at the database.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run())
}

// run executes the root command and maps the failure to an exit code: 2 for a
// usage error, 1 for anything else. Everything here returns; nothing calls
// os.Exit in the middle of a command, so deferred cleanup runs.
func run() int {
	root := newRootCmd()
	// A wrong flag or an unknown command is a usage error: exit 2.
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &usageError{err: err} })
	err := root.Execute()
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	}
	if isUsageError(err) {
		fmt.Fprintln(os.Stderr, "error:", err)
		fmt.Fprintln(os.Stderr, "run `capsa --help` for usage")
		return 2
	}
	fmt.Fprintln(os.Stderr, "error:", err)
	return 1
}

// isUsageError tells a wrong invocation from a failure of the command.
func isUsageError(err error) bool {
	if _, isUsage := errors.AsType[*usageError](err); isUsage {
		return true
	}
	msg := err.Error()
	for _, prefix := range []string{"unknown command", "unknown flag", "unknown shorthand flag", "accepts "} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

// usageError marks a mistake in invoking the command: an unknown flag or a
// missing argument.
type usageError struct{ err error }

func (u *usageError) Error() string { return u.err.Error() }
func (u *usageError) Unwrap() error { return u.err }

func usagef(format string, args ...any) error {
	return &usageError{err: fmt.Errorf(format, args...)}
}
