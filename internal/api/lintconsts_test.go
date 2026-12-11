// Package api: named constants for string literals repeated across the
// package's tests (testifylint/goconst). Test-only: none of these may leak
// into non-test files.
package api

const (
	// nameTest is the token name most tests create tokens under.
	nameTest = "test"
	// slugOps and slugBeta are the test bundles' slugs.
	slugOps  = "ops"
	slugBeta = "beta"
	// caseReadToken and caseUnknownBundle label the rows of
	// expected-failure tables: a read-scope token, a bundle that does not
	// exist.
	caseReadToken     = "a read token"
	caseUnknownBundle = "an unknown bundle"
	// The details an answer carries: an unknown bundle, an unknown task,
	// an unknown column of the board, a cursor that is not a number, and
	// the store's plain "not found".
	detailUnknownBundle    = "unknown bundle"
	detailNotFound         = "not found"
	detailUnknownTask      = "unknown task"
	detailUnknownColumn    = "unknown column"
	detailCursorNotANumber = "a cursor that is no number"
	// bodyTaskA creates the task at pathTaskA; opsDeployPath is the same
	// concept named by its bundle.
	bodyTaskA      = `{"title":"First","path":"tasks/a"}`
	titleFirst     = "First"
	bodyTaskSecond = `{"title":"Second","path":"tasks/second"}`
	pathTaskA      = "tasks/a"
	pathDeploy     = "howto/deploy"
	pathRollback   = "howto/rollback"
	opsDeployPath  = "ops/howto/deploy"
	// credentialSession and credentialBearer are the two credentials the
	// login tests try.
	credentialSession = "session"
	credentialBearer  = "bearer"
	// statusAll is the task filter's "every column"; the rest are the task
	// statuses of the same names.
	statusAll        = "all"
	statusOpen       = "open"
	statusInProgress = "in_progress"
	statusDone       = "done"
	statusCancelled  = "cancelled"
	statusFailed     = "failed"
	// fieldLogin is the "login" field of the console's answers.
	fieldLogin = "login"
	fieldRole  = "role"
	roleAdmin  = "admin"
	// pathTaskB is the second fixture task's path; pathTaskC the third's.
	pathTaskB = "tasks/b"
	pathTaskC = "tasks/c"
	// userAlice is the console user the login tests sign in as.
	userAlice = "alice"
	// headerSecFetchSite and headerOrigin are the fetch-metadata headers
	// the origin check reads.
	headerSecFetchSite = "Sec-Fetch-Site"
	headerOrigin       = "Origin"
	// methodPOST and methodGET are the admin API's methods.
	methodPOST = "POST"
	methodGET  = "GET"
	// caseNoPath labels the "body has no path" row of the refusal tables;
	// detailPathRequired is the detail such a refusal carries.
	caseNoPath         = "no path in the body"
	detailPathRequired = "the body needs the task's path"
	// The admin API's routes under test.
	urlTasks        = "/api/admin/bundles/ops/tasks"
	urlTasksReorder = "/api/admin/bundles/ops/tasks/reorder"
	urlTasksMove    = "/api/admin/bundles/ops/tasks/move"
	urlTasksEdit    = "/api/admin/bundles/ops/tasks/edit"
	urlTasksNotes   = "/api/admin/bundles/ops/tasks/notes"
	urlAudit        = "/api/admin/audit"
)
