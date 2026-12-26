package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
)

// The status reads ToolGroups. A list built by hand — nothing normalized it — names the groups the
// server puts on: the three on by default, memory beside a group that is neither core nor memory,
// core alone as core. The order is TokenGroups', which is not the list's, and Config.Tools is not
// rewritten.
func TestToolGroupsApplyTheServersRuleToAHandBuiltList(t *testing.T) {
	for _, c := range []struct {
		name  string
		tools []string
		want  []string
	}{
		{"none", nil, []string{"memory", "tasks", "lint"}},
		{"empty names alone", []string{"", " "}, []string{"memory", "tasks", "lint"}},
		{"a group", []string{"tasks"}, []string{"memory", "tasks"}},
		{"the one off by default", []string{"literal"}, []string{"memory", "literal"}},
		{"a padded name is read trimmed", []string{" tasks "}, []string{"memory", "tasks"}},
		{"core alone", []string{"core"}, []string{"core"}},
		{"core and a group", []string{"core", "tasks"}, []string{"tasks", "core"}},
		{"a name that is no group's is not added", []string{"bogus"}, []string{"memory"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc := New(nil, nil, nil, Config{Tools: c.tools})
			assert.Equal(t, c.want, svc.tokens.ToolGroups())
			assert.Equal(t, c.tools, svc.cfg.Tools, "Config.Tools is not rewritten")
		})
	}
}

// A registered plugin's group is grantable as the built-ins' are — the same list `--tools` reads: an
// account's grant with it stands, in the catalog's order, and the meet of a token's groups with its
// account's holds it; a name nothing registered is refused by the grant and met by nobody.
func TestARegisteredPluginsGroupIsGrantable(t *testing.T) {
	info := plugin.Info{ID: "tickets", Title: "Tickets", Group: "tickets", Section: "/tickets"}
	require.NoError(t, plugin.Register(info, nil))
	t.Cleanup(func() { require.True(t, plugin.Unregister(info.ID)) })

	assert.Equal(t, []string{groupMemory, "tasks", "lint", groupCore, "literal", "tickets"}, TokenGroups(), "the built-ins, then the plugin's group")

	grant, err := grantGroups("tickets,memory", true)
	require.NoError(t, err)
	assert.Equal(t, []string{groupMemory, "tickets"}, grant, "the catalog's order, whatever order the grant gave them in")

	assert.Equal(t, []string{groupCore, "tickets"}, groupsMet([]string{"core", "tickets"}, []string{"core", "tickets"}), "met where both sides carry it, core as every list does")
	assert.Equal(t, []string{groupCore, groupMemory, "tickets"}, groupsMet([]string{"tickets"}, []string{"tickets", groupMemory}), "and beside memory, which every list but core's alone holds")

	_, err = grantGroups("notes", true)
	assert.ErrorIs(t, err, ErrBadToolGroup, "a name nothing registered is refused")
	assert.Equal(t, []string{groupCore}, groupsMet([]string{"core", "notes"}, []string{"core", "notes"}), "and met by nobody: the meet holds core alone")
}
