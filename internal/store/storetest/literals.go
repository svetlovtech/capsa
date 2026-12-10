package storetest

// The literals the suite repeats: audit actions, search modes, tools, tool
// groups, the names of a table's cases, an actor.

const (
	actionTokenCreate   = "token.create"
	actionTokenRevoke   = "token.revoke"
	groupCore           = "core"
	groupTasks          = "tasks"
	caseByID            = "by id"
	caseByHash          = "by hash"
	caseByName          = "by name"
	actionConceptDelete = "concept.delete"
	actorAnn            = "ann"
	pathAMD             = "a.md"
	pathNotesA          = "notes/a"
	pathKept            = "kept"
	slugOther           = "other"
	harnessCLI          = "cli"
	modeVector          = "vector"
	modeFTS             = "fts"
	modeVectorRerank    = "vector+rerank"
	toolMemorySearch    = "memory_search"
	toolAdminSearch     = "admin_search"
	slugOld             = "old"
	tokenTok            = "tok"
)

// The fixture paths, the types and the model names the lifted tests name: the values the store's own tests use.
const (
	typeNote     = "Note"
	typePlaybook = "Playbook"

	pathTasks        = "tasks"
	pathTasksA       = "tasks/a"
	pathTasksB       = "tasks/b"
	pathTasksC       = "tasks/c"
	pathTasksT       = "tasks/t"
	pathNotesDep     = "notes/dep"
	pathNotesDepY    = "notes/dep/y"
	pathNotesDeployX = "notes/deploy/x"
	pathA1           = "a/1"
	pathA2           = "a/2"
	pathA3           = "a/3"
	pathA4           = "a/4"
	pathA5           = "a/5"
	pathAdam         = "adam"
	pathZeta         = "Zeta"
	pathNowhere      = "nowhere"
	pathSkillsX      = "skills/x"

	skillContentStub = "---\ntype: Skill\n---\nx\n"

	modelNew = "new"
	pathOld  = "old"
)
