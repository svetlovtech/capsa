package store

import (
	"slices"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// A type's currency rule is data: the table below says, for a type, the statuses its concepts stand at, whether
// they are current knowledge and whether a write of one takes the lease rule. The store reads it — the searches,
// the listings and the counts ask the store's two lists (internal/store/postgres), never a literal of a type or of a
// status.

// TypeRules answers the table of the types' rules as this process holds it: the core's rule for the Task, then the
// rules of every registered plugin in the registry's order. A type named twice keeps its first rule — the core's
// before a plugin's, a plugin's before the one after it. The answer is the caller's own.
func TypeRules() []sdk.TypeRule {
	// A Task is never current knowledge, whatever status it stands at, and a write of one takes the lease rule. Its
	// statuses are okf's own: okf.IsTaskStatus names every one of them.
	rules := []sdk.TypeRule{{
		Type:     okf.TaskType,
		Statuses: []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled},
		Current:  false,
		Leased:   true,
	}}
	for _, r := range plugin.Rules() {
		if slices.ContainsFunc(rules, func(kept sdk.TypeRule) bool { return kept.Type == r.Type }) {
			continue
		}
		// The statuses are the extension's own slice: the answer carries a copy, so a caller reaches no registered rule.
		r.Statuses = slices.Clone(r.Statuses)
		rules = append(rules, r)
	}
	return rules
}
