package main

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
)

const (
	versionDev = "dev"
)

// versionTag is the released version the tests of VersionOf write.
const versionTag = "0.2.0"

// A version's text (capsa.VersionOf): what a build set with -ldflags, and only
// at the `dev` default the main module's version of the build info without `v`.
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
		{"a tag, from a go install", versionDev, info("v0.2.0"), versionTag},
		{"a pseudo-version, from a go install at a branch", versionDev, info("v0.2.1-0.20261206175000-0123456789ab"), "0.2.1-0.20261206175000-0123456789ab"},
		{"a pre-release tag", versionDev, info("v0.3.0-rc1"), "0.3.0-rc1"},
		{"(devel), a build with -buildvcs=false", versionDev, info("(devel)"), versionDev},
		{"an empty version", versionDev, info(""), versionDev},
		{"a lone v", versionDev, info("v"), versionDev},
		{"no build info", versionDev, nil, versionDev},
		{"a set variable is itself", "1.2.3", info("v0.2.0"), "1.2.3"},
		{"a set variable is never overridden by the build info", "0.2.0-rc1", info("v0.2.0"), "0.2.0-rc1"},
		{"a set variable without build info", versionTag, nil, versionTag},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, capsa.VersionOf(tt.set, tt.info))
		})
	}
}

// A test binary is linked without -ldflags and carries no module version, so
// every place that prints the version says `dev`.
func TestATestBinarySaysDev(t *testing.T) {
	require.Equal(t, versionDev, version, "the test binary was linked without -X")
	require.Equal(t, versionDev, capsa.Version, "the test binary was linked without -X")
	assert.Equal(t, versionDev, buildVersion())
	assert.Equal(t, versionDev, capsa.BuildVersion())

	code, out := runArgs(t, "version")
	require.Equal(t, exitOK, code)
	assert.Equal(t, "dev\n", out.stdout)
	assert.Empty(t, out.stderr)

	code, out = runArgs(t, "--version")
	require.Equal(t, exitOK, code)
	assert.Equal(t, "capsa version dev\n", out.stdout)
	assert.Empty(t, out.stderr)
}

// The build answers of this binary: the version says `dev`; the commit is the revision the test build was
// stamped with, or empty where stamping is off; the backup's build is the commit with `-dirty` when the tree
// the binary was built from was not clean.
func TestBuildAnswersOfThisBinary(t *testing.T) {
	assert.Equal(t, versionDev, buildVersion())
	assert.Regexp(t, `^([0-9a-f]{40})?$`, buildCommit())
	b := build()
	assert.Equal(t, versionDev, b.Version)
	assert.Regexp(t, `^([0-9a-f]{40}(-dirty)?)?$`, b.Commit)
}

// The rule that turns a build info into the three answers: what a release build set wins for the version, else
// the main module's version without its leading `v`; the commit is the `vcs.revision` setting and the tree was
// not clean when `vcs.modified` says so — all empty and false without an info.
func TestBuildInfoOf(t *testing.T) {
	const revision = "0123456789abcdef0123456789abcdef01234567"
	with := func(settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{Settings: settings}
	}
	tests := []struct {
		name        string
		set         string // what -ldflags set
		info        *debug.BuildInfo
		wantVersion string
		wantCommit  string
		wantDirty   bool
	}{
		{"no build info", versionDev, nil, versionDev, "", false},
		{"an info without vcs settings", versionDev, with(), versionDev, "", false},
		{"a revision, a clean tree", versionDev, with(debug.BuildSetting{Key: "vcs.revision", Value: revision}), versionDev, revision, false},
		{"a revision, a dirty tree", versionDev, with(
			debug.BuildSetting{Key: "vcs.revision", Value: revision},
			debug.BuildSetting{Key: "vcs.modified", Value: "true"}), versionDev, revision, true},
		{"a modified flag that says false", versionDev, with(
			debug.BuildSetting{Key: "vcs.revision", Value: revision},
			debug.BuildSetting{Key: "vcs.modified", Value: "false"}), versionDev, revision, false},
		{"a modified flag without a revision", versionDev, with(debug.BuildSetting{Key: "vcs.modified", Value: "true"}), versionDev, "", true},
		{"a set version is itself", "1.2.3", with(debug.BuildSetting{Key: "vcs.revision", Value: revision}), "1.2.3", revision, false},
		{"a main module version without its v", versionDev, &debug.BuildInfo{Main: debug.Module{Version: "v0.2.0"}}, versionTag, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildInfoOf(tt.set, tt.info)
			assert.Equal(t, tt.wantVersion, got.version)
			assert.Equal(t, tt.wantCommit, got.commit)
			assert.Equal(t, tt.wantDirty, got.dirty)
		})
	}
}
