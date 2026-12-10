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
	actionConceptPut    = "concept.put"
	actionConceptDelete = "concept.delete"
	actorAnn            = "ann"
	actorImport         = "import"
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
	needleAB            = "a.b"
	pathMMD             = "m.md"
	pathUMD             = "u.md"
	pathZMD             = "z.md"
	typeNote            = "Note"
	kindLink            = "link"
	kindSource          = "source"
	kindDependsOn       = "depends_on"
	kindBlocks          = "blocks"
	pathA               = "a"
	pathB               = "b"
	pathC               = "c"
	pathD               = "d"
	pathNowhere         = "nowhere"
	pathTasksA          = "tasks/a"
	pathTasksB          = "tasks/b"
	pathTasksC          = "tasks/c"
	pathTasksD          = "tasks/d"
	pathTasksForeign    = "tasks/foreign"
	pathTasksX          = "tasks/x"
	slugElsewhere       = "elsewhere"
	// goneID is the id of no concept: nothing is stored at it.
	goneID                int64 = 1 << 40
	yamlDivider                 = "---"
	pathNotesLatin              = "notes/latin"
	pathNotesChanges            = "notes/changes"
	pathConventionsDeploy       = "conventions/deploy"
	wordStopBackup              = "创建备份之前先停止服务"
	termBackendRunetIP          = "backend_runet_ip"
	queryBackend                = "backend"
	tokenTok                    = "tok"
)

// The fixture paths, the types and the model names the lifted tests name: the values the store's own tests use.
const (
	typePlaybook = "Playbook"

	pathTasks        = "tasks"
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
	pathSkillsX      = "skills/x"

	skillContentStub = "---\ntype: Skill\n---\nx\n"

	modelNew = "new"
	pathOld  = "old"
)
