package main

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
)

// cmdPlugin is `capsa plugin`, in the usage tests.
const cmdPlugin = "plugin"

// statusOf decodes the one status `on` and `off` print.
func statusOf(t *testing.T, out captured) service.PluginStatus {
	t.Helper()
	var s service.PluginStatus
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &s), "stdout: %s\nstderr: %s", out.stdout, out.stderr)
	return s
}

// statusRows is every plugin's status as a process that reads the store now answers it.
func statusRows(t *testing.T, url string) []service.PluginStatus {
	t.Helper()
	rows, err := serviceOn(t, url).Plugins(t.Context())
	require.NoError(t, err)
	return rows
}

// jsonOf is a value as a command prints it: what two answers are compared by, a time's zone aside.
func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

// The plugins' switches from the command line: the console's two, with the command line as the audit's actor.
func TestPluginCommands(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv(envDatabaseURL, url)

	// A wrong invocation is a usage error, before any configuration is read: one that cannot be loaded
	// is never named.
	t.Setenv(envPlugins, "no-such-plugin")
	for _, args := range [][]string{
		{cmdPlugin, "on"}, {cmdPlugin, "off"}, {cmdPlugin, "on", "tasks", argExtra}, {cmdPlugin, "list", argExtra},
	} {
		code, out := runArgs(t, args...)
		assert.Equal(t, exitUsage, code, "%v", args)
		assert.NotContains(t, out.stderr, "configuration", "%v", args)
	}
	code, out := runArgs(t, cmdPlugin, "on", "nope")
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, `plugin on takes a plugin's id (tasks), not "nope"`)
	code, out = runArgs(t, cmdPlugin, "off", "Tasks") // an id is lower case, as the registry holds it
	assert.Equal(t, exitUsage, code, out.stderr)
	t.Setenv(envPlugins, "")

	// Alone, the command prints its help, as a bare capsa does.
	code, out = runArgs(t, cmdPlugin)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, usageHeader)
	for _, sub := range []string{"list", "on", "off"} {
		assert.Contains(t, out.stdout, "\n  "+sub+" ")
	}

	// The list is the registry's order, each status as the service answers it.
	code, out = runArgs(t, cmdPlugin, "list")
	require.Equal(t, exitOK, code, out.stderr)
	var listed struct {
		Plugins []service.PluginStatus `json:"plugins"`
	}
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &listed), out.stdout)
	assert.JSONEq(t, `{"plugins":`+jsonOf(t, statusRows(t, url))+`}`, out.stdout)
	require.Len(t, listed.Plugins, len(plugin.All))
	for i, p := range plugin.All {
		assert.Equal(t, p.ID, listed.Plugins[i].ID)
		assert.True(t, listed.Plugins[i].Enabled, "%s is on until a hand turns it", p.ID)
	}

	// off: the status printed is the store's — read again by another process — and the command line is
	// the hand it names.
	code, out = runArgs(t, cmdPlugin, "off", "tasks")
	require.Equal(t, exitOK, code, out.stderr)
	status := statusOf(t, out)
	assert.Equal(t, "tasks", status.ID)
	assert.False(t, status.Enabled)
	assert.False(t, status.Fixed)
	assert.Equal(t, cliPlugin, status.ChangedBy)
	require.NotNil(t, status.ChangedAt)
	assert.False(t, serviceOn(t, url).PluginOn("tasks"), "the row stands in the store")

	// on: the same, the other way.
	code, out = runArgs(t, cmdPlugin, "on", "tasks")
	require.Equal(t, exitOK, code, out.stderr)
	turned := statusOf(t, out)
	assert.True(t, turned.Enabled)
	assert.Equal(t, cliPlugin, turned.ChangedBy)
	assert.True(t, serviceOn(t, url).PluginOn("tasks"), "the row stands in the store")

	// A second on changes nothing: the row read from the store after it is the one read before it, and the
	// status printed is that row's.
	before := statusRows(t, url)
	require.Len(t, before, len(plugin.All))
	code, out = runArgs(t, cmdPlugin, "on", "tasks")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, before, statusRows(t, url), "a write that changes nothing writes no row")
	assert.JSONEq(t, jsonOf(t, before[0]), out.stdout)

	// A plugin the configuration fixed: the service's sentence, exit 1, nothing printed and nothing changed.
	t.Setenv(envPlugins, "tasks")
	code, out = runArgs(t, cmdPlugin, "off", "tasks")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, service.ErrPluginFixed.Error())
	assert.Contains(t, out.stderr, "CAPSA_PLUGINS")
	assert.True(t, serviceOn(t, url).PluginOn("tasks"))
}
