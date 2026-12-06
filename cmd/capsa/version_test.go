package main

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
)

// The one rule of a version's text (capsa.VersionOf): what a build set with
// -ldflags, and — only at the `dev` default — the main module's version of
// the build info without its leading `v`.
func TestVersionOf(t *testing.T) {
	info := func(mainVersion string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/svetlovtech/capsa", Version: mainVersion}}
	}
	tests := []struct {
		name string
		set  string // what -ldflags set
		info *debug.BuildInfo
		want string
	}{
		{"a tag, from a go install", "dev", info("v0.2.0"), "0.2.0"},
		{"a pseudo-version, from a go install at a branch", "dev", info("v0.2.1-0.20261206175000-0123456789ab"), "0.2.1-0.20261206175000-0123456789ab"},
		{"a pre-release tag", "dev", info("v0.3.0-rc1"), "0.3.0-rc1"},
		{"(devel), a build with -buildvcs=false", "dev", info("(devel)"), "dev"},
		{"an empty version", "dev", info(""), "dev"},
		{"a lone v", "dev", info("v"), "dev"},
		{"no build info", "dev", nil, "dev"},
		{"a set variable is itself", "1.2.3", info("v0.2.0"), "1.2.3"},
		{"a set variable is never overridden by the build info", "0.2.0-rc1", info("v0.2.0"), "0.2.0-rc1"},
		{"a set variable without build info", "0.2.0", nil, "0.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, capsa.VersionOf(tt.set, tt.info))
		})
	}
}

// A test binary is linked without -ldflags and carries no module version
// (a `go build` of a checkout is not like it: Go 1.27 stamps that one with
// the commit's pseudo-version): both variables are the `dev` default, the
// build info says `(devel)` or nothing, and every place that prints or
// answers the version says `dev`.
func TestATestBinarySaysDev(t *testing.T) {
	require.Equal(t, "dev", version, "the test binary was linked without -X")
	require.Equal(t, "dev", capsa.Version, "the test binary was linked without -X")
	assert.Equal(t, "dev", buildVersion())
	assert.Equal(t, "dev", capsa.BuildVersion())

	code, out := runArgs(t, "version")
	require.Equal(t, exitOK, code)
	assert.Equal(t, "dev\n", out.stdout)
	assert.Empty(t, out.stderr)

	code, out = runArgs(t, "--version")
	require.Equal(t, exitOK, code)
	assert.Equal(t, "capsa version dev\n", out.stdout)
	assert.Empty(t, out.stderr)
}
