package postgres

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// The store's two lists from the table of the types' rules. A unit test: no statement is sent and no server is
// started.

// rulesExt is an extension of the tests: rules and nothing else.
type rulesExt struct{ rules []sdk.TypeRule }

func (e rulesExt) Rules() []sdk.TypeRule { return e.rules }

var _ sdk.Extension = rulesExt{}

// todaysTable is the table as no plugin stands registered: the Task's rule alone.
func todaysTable(t *testing.T) []sdk.TypeRule {
	t.Helper()
	require.Empty(t, plugin.Rules(), "no plugin of this tree brings a type's rule")
	return store.TypeRules()
}

// The table of to-day gives the two lists the store's statements were written with: draft and stable are current
// knowledge, and the Task is never.
func TestListsOfTodaysTable(t *testing.T) {
	current, never := listsOf(todaysTable(t))
	assert.Equal(t, []string{okf.StatusDraft, okf.StatusStable}, current)
	assert.Equal(t, []string{okf.TaskType}, never)
}

// A rule whose concepts are current knowledge joins its statuses to the first list and stands outside the second; a
// rule whose are not names its type, and none of its statuses joins the first list.
func TestListsOfARuleJoinsByItsCurrency(t *testing.T) {
	current, never := listsOf([]sdk.TypeRule{
		{Type: "Recipe", Statuses: []string{okf.StatusDraft, "cooking"}, Current: true},
		{Type: "Ticket", Statuses: []string{"open", "done"}, Leased: true},
		{Type: okf.TaskType, Statuses: []string{okf.TaskOpen, okf.TaskDone}, Leased: true},
	})
	assert.Equal(t, []string{okf.StatusDraft, okf.StatusStable, "cooking"}, current, "a status named once, the core's two first")
	assert.Equal(t, []string{"Ticket", okf.TaskType}, never, "a Task's status is never current knowledge")
}

// The builder answers no nil slice: a table with no rule, one of current rules alone and one of the other kind alike.
func TestListsOfAnswerNoNilSlice(t *testing.T) {
	for name, rules := range map[string][]sdk.TypeRule{
		"no rule":       nil,
		"current alone": {{Type: "Note", Statuses: []string{okf.StatusStable}, Current: true}},
		"never alone":   {{Type: okf.TaskType}},
	} {
		current, never := listsOf(rules)
		assert.NotNil(t, current, "%s: the statuses", name)
		assert.NotNil(t, never, "%s: the types", name)
	}
	_, never := listsOf([]sdk.TypeRule{{Type: "Note", Statuses: []string{okf.StatusStable}, Current: true}})
	assert.Empty(t, never, "a current rule alone leaves no type never current — as an array")
}

// A Store built by hand holds no lists and is answered the table's own — never empty ones, which a statement would
// read as no row kept and no type excluded; one that holds both answers them, and one that holds a single of them
// is answered the table's for both.
func TestAStoreBuiltByHandAnswersTheTablesLists(t *testing.T) {
	current, never := listsOf(todaysTable(t))
	for name, s := range map[string]*Store{
		"the zero Store": {},
		"one list alone": {currentStatuses: []string{"held"}},
	} {
		got, gotNever := s.currentLists()
		assert.Equal(t, current, got, "%s: the statuses", name)
		assert.Equal(t, never, gotNever, "%s: the types", name)
	}
	held := &Store{currentStatuses: []string{"held"}, neverCurrent: []string{"Held"}}
	got, gotNever := held.currentLists()
	assert.Equal(t, []string{"held"}, got)
	assert.Equal(t, []string{"Held"}, gotNever)
}

// A Store built by hand reads the table at the ask: a rule registered while the process runs is in its answer.
func TestAStoreBuiltByHandReadsTheTableAtTheAsk(t *testing.T) {
	hand := &Store{}
	info := plugin.Info{ID: "lists", Title: "lists", Summary: "a plugin of the tests", Default: false}
	require.NoError(t, plugin.Register(info, rulesExt{rules: []sdk.TypeRule{{Type: "Ticket", Statuses: []string{"open"}, Leased: true}}}))
	t.Cleanup(func() { assert.True(t, plugin.Unregister("lists")) })
	_, never := hand.currentLists()
	assert.Equal(t, []string{okf.TaskType, "Ticket"}, never)
}

// Every status of the Task's rule is one okf.IsTaskStatus names: the store's table and the vocabulary agree.
func TestTheTasksStatusesAreOkfsOwn(t *testing.T) {
	rules := store.TypeRules()
	require.NotEmpty(t, rules)
	task := rules[0]
	require.Equal(t, okf.TaskType, task.Type)
	require.NotEmpty(t, task.Statuses)
	for _, status := range task.Statuses {
		assert.True(t, okf.IsTaskStatus(status), "%q is a task status", status)
	}
}

// okf.IsCurrent and the store's first list agree over the three statuses of the vocabulary and an unknown one: a
// concept the one calls current the other lists.
func TestIsCurrentAgreesWithTheLists(t *testing.T) {
	current, _ := listsOf(todaysTable(t))
	for _, status := range []string{okf.StatusDraft, okf.StatusStable, okf.StatusDeprecated, "archived"} {
		assert.Equal(t, slices.Contains(current, status), (&okf.Concept{Status: status}).IsCurrent(), "status %q", status)
	}
}
