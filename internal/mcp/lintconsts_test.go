package mcp

// lintconsts_test.go — the strings the tests of this package repeat, named once:
// goconst asks for a name where a literal carries one meaning three times or
// more. The same bytes in another role take another name of their own
// (testVersion, testCompany, groupsAll beside tokenAll); a name the package
// already has (groupMemory, groupCore, GroupTasks) is reused,
// not redefined.
const (
	// The fixture server and its tokens.
	testVersion = "test" // every fixture's Options.Version
	testCompany = "test" // the company every test token is created under
	opsBundle   = "ops"  // the bundle the fixtures' concepts live in
	tokenAll    = "all"  // the token that holds every scope
	tokenReader = "reader"
	tokenWriter = "writer"
	tokenAdmin  = "admin"
	groupsAll   = "all" // the parseGroups input that means every group

	// Group-set strings as parseGroups reads them and the ratchet's table keys them.
	groupsMemoryLint  = "memory+lint"
	groupsMemoryTasks = "memory,tasks"
	groupsCoreTasks   = "core,tasks"

	// The JSON keys of the tools' answers and input schemas.
	keyName              = "name"
	keyTitle             = "title"
	keyVersion           = "version"
	keyType              = "type"
	keyStatus            = "status"
	keyBundle            = "bundle"
	keyPath              = "path"
	keyPaths             = "paths"
	keyKind              = "kind"
	keyFields            = "fields"
	keyContent           = "content" // a write's, and a row's key in the ratchet's table
	keyLimit             = "limit"
	keyPut               = "put"
	keyDescription       = "description"
	keyInstructions      = "instructions"
	keyInstructionsEight = "instructions, eight rules"
	keyInstructionsSeven = "instructions, seven rules"
	keyTasks             = "tasks" // the task_list answer's array, not the group

	// The tools' names, as the catalog and the calls say them.
	toolMemorySearch    = "memory_search"
	toolMemoryGet       = "memory_get"
	toolMemoryLinks     = "memory_links"
	toolMemoryList      = "memory_list"
	toolMemoryMap       = "memory_map"
	toolMemoryStart     = "memory_start"
	toolMemoryChanges   = "memory_changes"
	toolMemoryDigest    = "memory_digest"
	toolMemoryDiff      = "memory_diff"
	toolMemoryWhoami    = "memory_whoami"
	toolMemoryEdit      = "memory_edit"
	toolMemoryDeprecate = "memory_deprecate"
	toolMemoryMove      = "memory_move"
	toolMemoryMerge     = "memory_merge"
	toolMemoryRestore   = "memory_restore"
	toolMemoryStore     = "memory_store"
	toolOKFLint         = "okf_lint"
	toolMemoryHealth    = "memory_health"
	toolTaskList        = "task_list"
	toolTaskClaim       = "task_claim"
	toolTaskCreate      = "task_create"
	toolTaskUpdate      = "task_update"
	toolTaskNote        = "task_note"

	fieldExpectedVersion = "expected_version" // the two writes' argument

	// The fixtures' other repeated strings.
	hintBundlePath  = "bundle path"          // the required-arguments hint
	typeNote        = "Note"                 // the fixture concepts' type
	statusStable    = "stable"               // the fixture concepts' status
	tierUnverified  = "unverified"           // the fixture concepts' trust tier
	modeVector      = "vector"               // the search answer's mode
	fmEnd           = "---"                  // the frontmatter's end line
	baseVersion     = "1.2.3"                // the whoami identity test's version
	errRunCancelled = "server run cancelled" // the Run call's failure message
)
