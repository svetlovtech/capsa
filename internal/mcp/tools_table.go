package mcp

import gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

// ToolLine is one row of the table a catalog is registered from, in the order tools/list
// answers it: the tool, the group it belongs to, whether the core group lists it, the scope it
// needs — the bit alone; its string is derived (scopes.name) — and its registration, the one
// thing a row cannot hold as plain data (gated makes it). memory_whoami is not in the table: it
// is not gated, and its line stands after the walk (registerTools). A plugin builds its rows
// with Gated; the built-ins' rows are the same type under their own name (toolLine).
type ToolLine struct {
	tool     *gomcp.Tool
	group    string
	core     bool
	scope    scopes
	register func(order *[]string, bounds argumentBounds, sdk *gomcp.Server)
}

// toolLine is the built-ins' name of the seam's row.
type toolLine = ToolLine

// Scope is the scope a row's tool needs, as the table carries it: the bit alone.
type Scope = scopes

// The two scopes a tool needs.
const (
	ScopeRead  = scRead
	ScopeWrite = scWrite
)

// Gated is a plugin's row: its tool, the group it stands under — the plugin's own — the scope it
// needs and its handler. Never a core tool: the core group lists the core's.
func Gated[In, Out any](tool *gomcp.Tool, group string, scope Scope, h gomcp.ToolHandlerFor[In, Out]) ToolLine {
	return gated(ToolLine{tool: tool, group: group, scope: scope}, h)
}

// ToolGroup is what a plugin gives of tools: the rows of its group, built for the door that mounts
// them — the handlers take the door's needs by Door — which registerTools walks after the built-ins'.
// A group the token's catalog does not hold — a plugin off, or a group CAPSA_TOOLS leaves out — keeps
// its rows out, and a tool not registered is an unknown one. A plugin without tools does not
// implement it.
type ToolGroup interface{ Tools(door Door) []ToolLine }

// gated is a tool's row of the table: the table's data and the handler. This is the one place
// the handler's two type parameters are named — once a tool: addTool takes them, so the row's
// registration is a closure that keeps them, the tool and the handler, and nothing of its own.
func gated[In, Out any](row toolLine, h gomcp.ToolHandlerFor[In, Out]) toolLine { //nolint:revive // the core's twin of Gated, the plugin's door: one row made two ways, and a third word would say less
	row.register = func(order *[]string, bounds argumentBounds, sdk *gomcp.Server) {
		addTool(order, bounds, sdk, row.tool, h)
	}
	return row
}

// toolLines is the built-in groups' rows: the first rows of the table, before a plugin's group
// appends its own (registerTools takes them as its last argument) — the tasks' five among them, the
// Tasks plugin's rows (internal/ext/tasks).
func (s *Server) toolLines() []toolLine {
	return []toolLine{
		gated(toolLine{tool: searchTool, group: groupMemory, core: true, scope: scRead}, s.search),
		gated(toolLine{tool: contextTool, group: groupMemory, scope: scRead}, s.pack),
		gated(toolLine{tool: readTool, group: groupMemory, scope: scRead}, s.read),
		gated(toolLine{tool: getTool, group: groupMemory, core: true, scope: scRead}, s.get),
		gated(toolLine{tool: fileTool, group: groupMemory, scope: scRead}, s.file),
		gated(toolLine{tool: linksTool, group: groupMemory, core: true, scope: scRead}, s.links),
		gated(toolLine{tool: listTool, group: groupMemory, scope: scRead}, s.list),
		gated(toolLine{tool: mapTool, group: groupMemory, scope: scRead}, s.mapBundle),
		gated(toolLine{tool: changesTool, group: groupMemory, scope: scRead}, s.changes),
		gated(toolLine{tool: digestTool, group: groupMemory, scope: scRead}, s.digest),
		gated(toolLine{tool: diffTool, group: groupMemory, scope: scRead}, s.diffVersions),
		gated(toolLine{tool: editTool, group: groupMemory, core: true, scope: scWrite}, s.edit),
		gated(toolLine{tool: putTool, group: groupMemory, core: true, scope: scWrite}, s.put),
		gated(toolLine{tool: attachTool, group: groupMemory, scope: scWrite}, s.attach),
		gated(toolLine{tool: deprecateTool, group: groupMemory, scope: scWrite}, s.deprecate),
		gated(toolLine{tool: moveTool, group: groupMemory, scope: scWrite}, s.move),
		gated(toolLine{tool: mergeTool, group: groupMemory, scope: scWrite}, s.merge),
		gated(toolLine{tool: restoreTool, group: groupMemory, scope: scWrite}, s.restore),
		gated(toolLine{tool: grepTool, group: GroupLiteral, scope: scRead}, s.grep),
		gated(toolLine{tool: lintTool, group: groupLint, scope: scRead}, s.lint),
		gated(toolLine{tool: healthTool, group: groupLint, scope: scRead}, s.health),
	}
}
