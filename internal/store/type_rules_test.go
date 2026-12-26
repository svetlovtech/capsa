package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// The table of the types' rules: the core's rule for the Task first, a plugin's after it, a type named twice once.
// A unit test: the registry and the table, no server.

// rulesExt is an extension of the tests: rules and nothing else.
type rulesExt struct{ rules []sdk.TypeRule }

func (e rulesExt) Rules() []sdk.TypeRule { return e.rules }

var _ sdk.Extension = rulesExt{}

// registerRules registers a plugin of the id given with the rules given, and takes it out again with the test.
func registerRules(t *testing.T, id string, rules ...sdk.TypeRule) {
	t.Helper()
	info := plugin.Info{ID: id, Title: id, Summary: "a plugin of the tests", Default: false}
	require.NoError(t, plugin.Register(info, rulesExt{rules: rules}))
	t.Cleanup(func() { assert.True(t, plugin.Unregister(id), "the registry is left as the test found it") })
}

// typesOf names the types of a table, in its order.
func typesOf(rules []sdk.TypeRule) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		out = append(out, r.Type)
	}
	return out
}

// The join's order: the core's rule stands first with the Task's statuses from okf, and a plugin's follow in the
// order the registry holds them — the order of their registration.
func TestTypeRulesJoinTheCoresRuleAndThePluginsInOrder(t *testing.T) {
	registerRules(t, "first", sdk.TypeRule{Type: "First"})
	registerRules(t, "second", sdk.TypeRule{Type: "Second"})

	rules := TypeRules()
	require.Len(t, rules, 3)
	task := rules[0]
	assert.Equal(t, okf.TaskType, task.Type, "the core's rule is the first")
	assert.Equal(t, []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled}, task.Statuses)
	assert.False(t, task.Current, "a Task is never current knowledge")
	assert.True(t, task.Leased, "a write of a Task takes the lease rule")
	assert.Equal(t, []string{"First", "Second"}, typesOf(rules[1:]), "the registry's order: earlier, later")
}

// A type named twice keeps its first rule: a plugin's rule never stands over the core's, and a plugin's second
// rule never over its first.
func TestATypeNamedTwiceKeepsItsFirstRule(t *testing.T) {
	first := sdk.TypeRule{Type: "Ticket", Statuses: []string{okf.StatusDraft, okf.StatusStable}, Current: true}
	second := sdk.TypeRule{Type: "Ticket", Statuses: []string{okf.StatusDeprecated}, Leased: true}
	registerRules(t, "tickets", first, second)
	registerRules(t, "again", sdk.TypeRule{Type: okf.TaskType, Current: true}, sdk.TypeRule{Type: "Ticket", Current: false})

	rules := TypeRules()
	assert.Equal(t, []string{okf.TaskType, "Ticket"}, typesOf(rules), "each type once, in the order it is first named")
	assert.Equal(t, first, rules[1])
	assert.False(t, rules[0].Current, "the core's rule for the Task stands over a plugin's")
}

// A rule registered by a test joins the table, and leaves it with the test: the table is read again at every ask.
func TestARuleRegisteredJoinsTheTableAndLeavesIt(t *testing.T) {
	assert.Equal(t, []string{okf.TaskType}, typesOf(TypeRules()), "to-day's table holds the Task alone")
	info := plugin.Info{ID: "recipes", Title: "recipes", Summary: "a plugin of the tests", Default: false}
	require.NoError(t, plugin.Register(info, rulesExt{rules: []sdk.TypeRule{{Type: "Recipe", Statuses: []string{okf.StatusDraft, okf.StatusStable}, Current: true}}}))
	assert.Equal(t, []string{okf.TaskType, "Recipe"}, typesOf(TypeRules()))

	require.True(t, plugin.Unregister("recipes"))
	assert.Equal(t, []string{okf.TaskType}, typesOf(TypeRules()), "the table is read again at every ask, never held")
}

// The answer is a copy: a caller that changes it changes no rule the next caller reads.
func TestTypeRulesAnswerACopy(t *testing.T) {
	rules := TypeRules()
	rules[0].Type, rules[0].Statuses[0] = "changed", "changed"
	assert.Equal(t, okf.TaskType, TypeRules()[0].Type)
	assert.Equal(t, okf.TaskOpen, TypeRules()[0].Statuses[0])
}

// A plugin's rule too: its statuses are the extension's own slice, and the answer carries a copy — a caller that
// changes them reaches neither the registered rule nor the next caller's answer. The rule asked for is its own
// literal, apart from the one registered, so the two share no array.
func TestTypeRulesAnswerACopyOfAPluginsStatuses(t *testing.T) {
	registerRules(t, "recipes", sdk.TypeRule{Type: "Recipe", Statuses: []string{okf.StatusDraft, "cooking"}, Current: true})
	want := sdk.TypeRule{Type: "Recipe", Statuses: []string{okf.StatusDraft, "cooking"}, Current: true}

	first := TypeRules()
	require.Len(t, first, 2)
	assert.Equal(t, want, first[1])
	first[1].Statuses[0] = "changed"
	assert.Equal(t, want, plugin.Rules()[0], "the registered rule is as its extension gave it")
	assert.Equal(t, want, TypeRules()[1], "and the next answer")
}
