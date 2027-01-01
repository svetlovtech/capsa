package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/ext/tasks"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

// Without this TestMain nothing stops the binary's server when its tests end: a container is left running after every run.
// The default home is an empty directory of the test binary's own: no test reads the host's home, and a command
// that names no env file and stands in no .env finds none.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "capsa-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	capsa.SetHomeLookup(func() (string, error) { return home, nil })
	// The Tasks plugin's rows are mounted for a server by the registry's entry: a test that builds a
	// server without the composition root lists the catalog the binary answers only once the extension
	// is attached, as the root does — its own call replaces this one.
	if err := plugin.Attach(plugin.Tasks.ID, tasks.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := testdb.Main(m)
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// Command names, the help header, and the `--name` flag of the usage tests.
const (
	usageHeader = "Usage:"
	cmdToken    = "token"
	cmdVersion  = "version"
	cmdMCP      = "mcp"
	cmdUser     = "user"
)

// testCall is one call to a provider, as a client reports it.
var testCall = usage.Call{Role: usage.RoleEmbeddings, Kind: usage.KindQuery, Model: "test-model", Host: "provider.invalid"}

// A wrong invocation is exit 2, a failing command 1, help and version 0.
func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		noURL    bool // the case needs no database configured
		wantCode int
		wantOut  string // "" for no particular output
		wantErr  string
	}{
		{name: "bare capsa prints help", wantCode: exitOK, wantOut: usageHeader},
		{name: "help", args: []string{"help"}, wantCode: exitOK, wantOut: usageHeader},
		{name: "--help", args: []string{"--help"}, wantCode: exitOK, wantOut: usageHeader},
		{name: "a command group without a subcommand prints help", args: []string{cmdToken}, wantCode: exitOK, wantOut: usageHeader},
		{name: cmdVersion, args: []string{cmdVersion}, wantCode: exitOK, wantOut: buildVersion() + "\n"},
		{name: "--version", args: []string{"--version"}, wantCode: exitOK, wantOut: "capsa version " + buildVersion()},
		{name: "an unknown command", args: []string{"nope"}, wantCode: exitUsage, wantErr: `unknown command "nope"`},
		{name: "an unknown flag", args: []string{cmdVersion, "--bogus"}, wantCode: exitUsage, wantErr: "unknown flag: --bogus"},
		{name: "an unknown shorthand flag", args: []string{cmdVersion, "-x"}, wantCode: exitUsage, wantErr: "unknown shorthand flag: 'x'"},
		{name: "a stray argument", args: []string{cmdVersion, argExtra}, wantCode: exitUsage, wantErr: msgUnknownCommand},
		{name: "a stray argument on a subcommand", args: []string{cmdToken, "revoke", flagName, "x", argExtra}, wantCode: exitUsage, wantErr: msgUnknownCommand},
		{name: "import without its flags", args: []string{cmdImport}, wantCode: exitUsage, wantErr: "import needs --dir and --slug"},
		{name: "export without its flags", args: []string{cmdExport}, wantCode: exitUsage, wantErr: "export needs --dir and --slug"},
		{name: "a command without a server configured", args: []string{"stats"}, noURL: true, wantCode: exitFail, wantErr: "configuration: CAPSA_DATABASE_URL is required"},
		{name: "a subcommand without a server configured", args: []string{cmdToken, "revoke", flagName, "x"}, noURL: true, wantCode: exitFail, wantErr: "configuration:"},
		{name: "a server that does not answer", args: []string{"stats"}, wantCode: exitFail, wantErr: "error: open the database: CAPSA_DATABASE_URL:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			if tt.noURL {
				t.Setenv(envDatabaseURL, "")
			} else {
				// The cases that reach the server must fail on it: a closed port fails at once.
				t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
			}
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, tt.wantCode, code)
			assert.Contains(t, out.stdout, tt.wantOut)
			assert.Contains(t, out.stderr, tt.wantErr)
			if tt.wantCode == exitUsage {
				assert.Contains(t, out.stderr, "run `capsa --help` for usage", "a usage error points at the help")
				assert.Empty(t, out.stdout, "nothing is printed as a result")
			}
		})
	}
}

// recordingSink keeps the batches the meter sent it: the flushes of a run.
type recordingSink struct {
	mu      sync.Mutex
	batches [][]usage.Delta
}

func (s *recordingSink) Grow(_ context.Context, deltas []usage.Delta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, deltas)
	return nil
}

func (s *recordingSink) sent() [][]usage.Delta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.batches)
}

// recordingStore counts its closes: the rest of a store is nobody's in a test that opens none.
type recordingStore struct {
	store.Store
	closes atomic.Int64
}

func (s *recordingStore) Close() error {
	s.closes.Add(1)
	return nil
}

// A command's end closes the root's cli on every way out of run, a failing command's too: what the meter holds is
// sent, and the store is closed. Cobra runs a PersistentPostRun after a run that succeeded alone, so the close is
// run's own — a failing command's provider calls reach the usage.
func TestRunClosesTheCLIOnEveryWayOut(t *testing.T) {
	tests := []struct {
		name     string
		err      error // what the command's run answers
		wantCode int
		wantErr  string
	}{
		{name: "a command that fails", err: errors.New("the command failed"), wantCode: exitFail, wantErr: "error: the command failed"},
		{name: "a command that succeeds", wantCode: exitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			t.Setenv(envDatabaseURL, "postgres://u:p@db:5432/capsa") // the configuration is read; no database is opened
			sink := &recordingSink{}
			st := &recordingStore{}
			var meter *usage.Meter
			// The command of the test takes a store and reports one call to the meter, as a command that used a
			// provider does, then answers what the case says.
			newRoot = func() (*cobra.Command, *cli) {
				root, c := newRootCmd()
				root.AddCommand(&cobra.Command{
					Use: "probing",
					RunE: func(*cobra.Command, []string) error {
						c.st, meter = st, c.cfg.Meter
						meter.Bind(sink)
						meter.Report(testCall)
						return tt.err
					},
				})
				return root, c
			}
			t.Cleanup(func() { newRoot = newRootCmd })

			code, out := runArgs(t, "probing")
			assert.Equal(t, tt.wantCode, code)
			assert.Contains(t, out.stderr, tt.wantErr)
			assert.Equal(t, int64(1), st.closes.Load(), "the store is closed at the command's end")
			sent := sink.sent()
			require.Len(t, sent, 1, "the meter's last flush is sent at the command's end")
			require.Len(t, sent[0], 1)
			assert.Equal(t, int64(1), sent[0][0].Calls, "the call the command reported")

			meter.Report(testCall)
			rows, calls := meter.Held()
			assert.Zero(t, rows, "the meter is closed: a call reported after the command's end is nobody's")
			assert.Zero(t, calls)
		})
	}
}

func TestIsUsageError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"a wrapped usage error", fmt.Errorf("run: %w", &usageError{err: errors.New("unknown flag: --x")}), true},
		{"a usage error at the top", usagef("x"), true},
		{`cobra's unknown command`, errors.New(`unknown command "x" for "capsa"`), true},
		{"cobra's wrong number of arguments", errors.New("accepts 1 arg(s), received 0"), true},
		{"a failing command", errors.New("connection refused"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isUsageError(tt.err))
		})
	}

	// usagef formats its message, and the cause stays reachable.
	err := usagef("%s needs --dir", cmdImport)
	assert.Equal(t, "import needs --dir", err.Error())
	var ue *usageError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, "import needs --dir", errors.Unwrap(err).Error())
}
