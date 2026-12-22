// Package tasks is the Tasks plugin of capsa, compiled in: tasks with a lease, claimed and closed by
// agents, and the Board that lists them. The package is the contract's place for a plugin
// (docs/plugins-contract.md §5): it imports the sdk and okf alone, and never a sibling plugin. Its
// rule on the Task type is what it brings; its tools, its routes and its passes are mounted by the
// doors that own them.
package tasks

import (
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// Plugin is the Tasks plugin's extension.
type Plugin struct{}

// New answers the Tasks plugin's extension.
func New() *Plugin { return &Plugin{} }

// Rules answers the Task's rule: its statuses are okf's own, a Task is never current knowledge, and a
// write of one takes the lease rule. The core spells the same rule first in the table of the types'
// rules, and a type named twice keeps its first rule. The answer is a fresh slice at every call.
func (*Plugin) Rules() []sdk.TypeRule {
	return []sdk.TypeRule{{
		Type:     okf.TaskType,
		Statuses: []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled},
		Current:  false,
		Leased:   true,
	}}
}

var _ sdk.Extension = (*Plugin)(nil)
