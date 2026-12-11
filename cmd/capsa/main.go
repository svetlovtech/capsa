// Command capsa is a memory and knowledge base for AI agents: OKF bundles
// in PostgreSQL, served over MCP and an admin API. Every setting is a CAPSA_*
// variable; .env.example lists them.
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

// buildVersion is the version the commands print: what a release build set,
// else what the build info says of the main module.
func buildVersion() string {
	info, _ := debug.ReadBuildInfo() // nil when the binary carries no build info
	return capsa.VersionOf(version, info)
}

func main() {
	os.Exit(run())
}

// run returns the exit code: nothing calls os.Exit inside a command, so its
// deferred cleanup runs.
func run() int {
	root := newRootCmd()
	// Wrapped, so isUsageError tells a wrong flag from a failing command.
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

// usagePrefixes: cobra's unknown-command and wrong-argument errors bypass
// FlagErrorFunc, so they are known by their text.
var usagePrefixes = []string{"unknown command", "unknown flag", "unknown shorthand flag", "accepts "}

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

// usageError marks a wrong invocation: an unknown flag, a missing argument.
type usageError struct{ err error }

func (u *usageError) Error() string { return u.err.Error() }
func (u *usageError) Unwrap() error { return u.err }

func usagef(format string, args ...any) error {
	return &usageError{err: fmt.Errorf(format, args...)}
}
