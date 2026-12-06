// Command capsa is a memory and knowledge base for AI agents: OKF v0.3
// bundles in HelixDB, search by meaning and by words over MCP (/mcp), an
// admin API (/api/admin), bearer tokens with scopes, audit and query logs.
// Nothing is hosted but the database: the binary builds the indexes of its
// graph at every start. It stores plaintext.
//
// Settings come from the environment or an env file (CAPSA_*); see
// .env.example. CAPSA_HELIX_URL points at the HelixDB server.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
)

// Exit codes: 0 success, 1 failure, 2 usage error.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

// buildVersion is the version the commands print and answer: `version` when a
// release build set it, and otherwise what the build info says of the main
// module — the rule of capsa.VersionOf, the one the server's version goes
// through — so a `go install …@v0.2.0` says `0.2.0` and a build with
// `-buildvcs=false` says `dev`.
func buildVersion() string {
	info, _ := debug.ReadBuildInfo() // nil when the binary carries no build info
	return capsa.VersionOf(version, info)
}

func main() {
	os.Exit(run())
}

// run executes the root command and maps the failure to an exit code.
// Everything here returns; nothing calls os.Exit in the middle of a command,
// so deferred cleanup runs.
func run() int {
	root := newRootCmd()
	// A wrong flag is a usage error: cobra's own parse errors are wrapped so
	// isUsageError can tell them from a failing command.
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &usageError{err: err} })
	err := root.Execute()
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	fmt.Fprintln(os.Stderr, "error:", err)
	if !isUsageError(err) {
		return exitFail
	}
	fmt.Fprintln(os.Stderr, "run `capsa --help` for usage")
	return exitUsage
}

// usagePrefixes are the messages cobra answers an unknown command or a wrong
// number of arguments with: they bypass FlagErrorFunc, so they are recognised
// by their text.
var usagePrefixes = []string{"unknown command", "unknown flag", "unknown shorthand flag", "accepts "}

// isUsageError tells a wrong invocation from a failure of the command.
func isUsageError(err error) bool {
	if _, isUsage := errors.AsType[*usageError](err); isUsage {
		return true
	}
	msg := err.Error()
	for _, prefix := range usagePrefixes {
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
