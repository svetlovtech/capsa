package mcp

import gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

// toolLine is one row of the table a catalog is registered from, in the order tools/list
// answers it: the tool, the group it belongs to, whether the core group lists it, the scope it
// needs — the bit alone; its string is derived (scopes.name) — and its registration, the one
// thing a row cannot hold as plain data (gated makes it). memory_whoami is not in the table: it
// is not gated, and its line stands after the walk (registerTools).
type toolLine struct {
	tool     *gomcp.Tool
	group    string
	core     bool
	scope    scopes
	register func(order *[]string, bounds argumentBounds, sdk *gomcp.Server)
}

// gated is a tool's row of the table: the table's data and the handler. This is the one place
// the handler's two type parameters are named — once a tool: addTool takes them, so the row's
// registration is a closure that keeps them, the tool and the handler, and nothing of its own.
func gated[In, Out any](row toolLine, h gomcp.ToolHandlerFor[In, Out]) toolLine {
	row.register = func(order *[]string, bounds argumentBounds, sdk *gomcp.Server) {
		addTool(order, bounds, sdk, row.tool, h)
	}
	return row
}

// toolLines is the built-in groups' rows: the first rows of the table, before a plugin's group
// appends its own (registerTools takes them as its last argument).
func (s *Server) toolLines() []toolLine {
	return []toolLine{
		gated(toolLine{tool: searchTool, group: GroupMemory, core: true, scope: scRead}, s.search),
		gated(toolLine{tool: contextTool, group: GroupMemory, scope: scRead}, s.pack),
		gated(toolLine{tool: getTool, group: GroupMemory, core: true, scope: scRead}, s.get),
		gated(toolLine{tool: fileTool, group: GroupMemory, scope: scRead}, s.file),
		gated(toolLine{tool: linksTool, group: GroupMemory, core: true, scope: scRead}, s.links),
		gated(toolLine{tool: listTool, group: GroupMemory, scope: scRead}, s.list),
		gated(toolLine{tool: changesTool, group: GroupMemory, scope: scRead}, s.changes),
		gated(toolLine{tool: editTool, group: GroupMemory, core: true, scope: scWrite}, s.edit),
		gated(toolLine{tool: putTool, group: GroupMemory, core: true, scope: scWrite}, s.put),
		gated(toolLine{tool: attachTool, group: GroupMemory, scope: scWrite}, s.attach),
		gated(toolLine{tool: deprecateTool, group: GroupMemory, scope: scWrite}, s.deprecate),
		gated(toolLine{tool: moveTool, group: GroupMemory, scope: scWrite}, s.move),
		gated(toolLine{tool: mergeTool, group: GroupMemory, scope: scWrite}, s.merge),
		gated(toolLine{tool: restoreTool, group: GroupMemory, scope: scWrite}, s.restore),
		gated(toolLine{tool: grepTool, group: GroupLiteral, scope: scRead}, s.grep),
		gated(toolLine{tool: lintTool, group: GroupLint, scope: scRead}, s.lint),
		gated(toolLine{tool: healthTool, group: GroupLint, scope: scRead}, s.health),
		gated(toolLine{tool: taskListTool, group: GroupTasks, scope: scRead}, s.taskList),
		gated(toolLine{tool: taskClaimTool, group: GroupTasks, scope: scWrite}, s.taskClaim),
		gated(toolLine{tool: taskCreateTool, group: GroupTasks, scope: scWrite}, s.taskCreate),
		gated(toolLine{tool: taskUpdateTool, group: GroupTasks, scope: scWrite}, s.taskUpdate),
		gated(toolLine{tool: taskNoteTool, group: GroupTasks, scope: scWrite}, s.taskNote),
	}
}
