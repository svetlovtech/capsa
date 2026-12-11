package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
			assert.Equal(t, c.want, svc.ToolGroups())
			assert.Equal(t, c.tools, svc.cfg.Tools, "Config.Tools is not rewritten")
		})
	}
}
