// Package tasks is the Tasks plugin of capsa, compiled in: tasks with a lease, claimed and closed by
// agents, and the Board that lists them. The package is the contract's place for a plugin
// (docs/plugins-contract.md §5): it imports the sdk, okf, the doors that mount its tools, its routes and its
// passes (internal/mcp, internal/api, internal/worker) and — while the domain stands in the service — the
// service and the store's types it answers with, and never a sibling plugin. Its rule on the Task type, its
// five tools, its seventeen routes and its two passes are what it brings; the tools' rows are built for the
// door at the mount, the routes' rows for the door at the table's every build, and the passes' rows for the
// door that owns the worker's list.
package tasks

import (
	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/worker"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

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

// Tools answers the plugin's rows for the door that mounts them — task_list, task_claim, task_create,
// task_update and task_note, in the order tools/list answered them as the built-ins' last rows — under
// the tasks group, never a core tool. One set of handlers a mount, each with the door's own service,
// budget and logger; the tools themselves are the package's one value, as a built-in's is.
func (*Plugin) Tools(door mcp.Door) []mcp.ToolLine {
	t := &tools{door: door}
	return []mcp.ToolLine{
		mcp.Gated(taskListTool, mcp.GroupTasks, mcp.ScopeRead, t.taskList),
		mcp.Gated(taskClaimTool, mcp.GroupTasks, mcp.ScopeWrite, t.taskClaim),
		mcp.Gated(taskCreateTool, mcp.GroupTasks, mcp.ScopeWrite, t.taskCreate),
		mcp.Gated(taskUpdateTool, mcp.GroupTasks, mcp.ScopeWrite, t.taskUpdate),
		mcp.Gated(taskNoteTool, mcp.GroupTasks, mcp.ScopeWrite, t.taskNote),
	}
}

var _ mcp.ToolGroup = (*Plugin)(nil)

var _ api.Routes = (*Plugin)(nil)

var _ worker.Passes = (*Plugin)(nil)
