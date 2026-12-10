package storetest

// The literals the suite repeats: audit actions, search modes, tools, tool
// groups, the names of a table's cases, an actor.

const (
	actionTokenCreate = "token.create"
	actionTokenRevoke = "token.revoke"
	groupCore         = "core"
	groupTasks        = "tasks"
	caseByID          = "by id"
	caseByHash        = "by hash"
	caseByName        = "by name"
	harnessCLI        = "cli"
	modeVector        = "vector"
	modeFTS           = "fts"
	modeVectorRerank  = "vector+rerank"
	toolMemorySearch  = "memory_search"
	toolAdminSearch   = "admin_search"
	tokenTok          = "tok"
)
