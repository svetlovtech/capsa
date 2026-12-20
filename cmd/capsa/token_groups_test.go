package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
)

// A registered plugin's group is a token's too: `--tools` naming it passes the check a token is minted
// behind, beside a built-in's; a name nothing registered is a usage error as before. The door reads the
// registry's names through the service's TokenGroups — the one list every door reads.
func TestCheckToolGroupsAcceptsARegisteredPluginsGroup(t *testing.T) {
	info := plugin.Info{ID: "tickets", Title: "Tickets", Group: "tickets", Section: "/tickets"}
	require.NoError(t, plugin.Register(info, nil))
	t.Cleanup(func() { require.True(t, plugin.Unregister(info.ID)) })

	assert.Contains(t, service.TokenGroups(), "tickets", "the registry names the plugin's group")
	assert.NoError(t, checkToolGroups("memory,tickets"))
	assert.NoError(t, checkToolGroups(""))

	err := checkToolGroups("memory,notes")
	require.Error(t, err)
	assert.True(t, isUsageError(err), "an unknown group is a usage error: %v", err)
	assert.Contains(t, err.Error(), "memory, tasks, lint, core, literal, tickets", "the message names the registry's names")
}

// Without the plugin the same name is refused: the list is the registry's as it stands, nothing cached.
func TestCheckToolGroupsRefuseANameNothingRegistered(t *testing.T) {
	err := checkToolGroups("tickets")
	require.Error(t, err)
	assert.True(t, isUsageError(err))
}
