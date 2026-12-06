package main

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// Every test package that uses testdb has this TestMain — without it the
// harness's server dies with the binary on Linux, but its directory stays.
func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

// Every way of invoking capsa wrongly is exit 2 with the usage hint; a
// command that fails is exit 1; help and version are exit 0.
func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		noURL    bool // the case needs no database configured
		wantCode int
		wantOut  string // "" for no particular output
		wantErr  string
	}{
		{name: "bare capsa prints help", wantCode: exitOK, wantOut: "Usage:"},
		{name: "help", args: []string{"help"}, wantCode: exitOK, wantOut: "Usage:"},
		{name: "--help", args: []string{"--help"}, wantCode: exitOK, wantOut: "Usage:"},
		{name: "a command group without a subcommand prints help", args: []string{"token"}, wantCode: exitOK, wantOut: "Usage:"},
		{name: "version", args: []string{"version"}, wantCode: exitOK, wantOut: buildVersion() + "\n"},
		{name: "--version", args: []string{"--version"}, wantCode: exitOK, wantOut: "capsa version " + buildVersion()},
		{name: "an unknown command", args: []string{"nope"}, wantCode: exitUsage, wantErr: `unknown command "nope"`},
		{name: "an unknown flag", args: []string{"version", "--bogus"}, wantCode: exitUsage, wantErr: "unknown flag: --bogus"},
		{name: "an unknown shorthand flag", args: []string{"version", "-x"}, wantCode: exitUsage, wantErr: "unknown shorthand flag: 'x'"},
		{name: "a stray argument", args: []string{"version", "extra"}, wantCode: exitUsage, wantErr: `unknown command "extra"`},
		{name: "a stray argument on a subcommand", args: []string{"token", "revoke", "--name", "x", "extra"}, wantCode: exitUsage, wantErr: `unknown command "extra"`},
		{name: "import without its flags", args: []string{"import"}, wantCode: exitUsage, wantErr: "import needs --dir and --slug"},
		{name: "export without its flags", args: []string{"export"}, wantCode: exitUsage, wantErr: "export needs --dir and --slug"},
		{name: "a command without a server configured", args: []string{"stats"}, noURL: true, wantCode: exitFail, wantErr: "configuration: CAPSA_HELIX_URL is required"},
		{name: "a subcommand without a server configured", args: []string{"token", "revoke", "--name", "x"}, noURL: true, wantCode: exitFail, wantErr: "configuration:"},
		{name: "a server that does not answer", args: []string{"stats"}, wantCode: exitFail, wantErr: "error: configuration:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			if tt.noURL {
				t.Setenv("CAPSA_HELIX_URL", "")
			} else {
				// The cases that reach the server are the ones that must
				// fail on it: a closed port fails at once.
				t.Setenv("CAPSA_HELIX_URL", refusingURL(t))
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
	err := usagef("%s needs --dir", "import")
	assert.Equal(t, "import needs --dir", err.Error())
	var ue *usageError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, "import needs --dir", errors.Unwrap(err).Error())
}
