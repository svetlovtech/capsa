package tasks

import (
	"net/http"
	"reflect"

	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The document's tag of the tasks' lines, and what it says of every one: the routes are the tasks
// plugin's, and are gone while it is off.
const (
	kindTasks   = "tasks"
	tasksOffDoc = "404 while the tasks plugin is off"
)

// Routes answers the plugin's eighteen rows for the door that mounts them, in the order the admin
// API lists them: thirteen both APIs have and five the console's alone — under /api/admin in the
// document, as the thirteen are under both doors. The handlers are the door's
// own — they stay with their helpers in internal/api until the handlers' move — and the rows name
// them as method values, never a call; the body and the answer the document derives are the
// handlers' own types. The door sets the group: no row says it.
func (*Plugin) Routes(door *api.Handler) []api.Route {
	return []api.Route{
		api.OnBoth("GET", "/bundles/{slug}/tasks", store.ScopeRead, door.ListTasks, &api.Doc{Refuses: tasksOffDoc, Summary: "A bundle's tasks, one page", Kind: kindTasks, Answer: reflect.TypeFor[api.TaskListView](),
			Query: []api.Query{{Name: "status", Type: "string", Description: "one status"}, {Name: "prefix", Type: "string", Description: "the paths under it"}, {Name: "limit", Type: "integer", Description: "0: the default page"}, {Name: "cursor", Type: "string", Description: "where the last page stopped"}}}),
		api.OnConsole("GET", "/bundles/{slug}/tasks/board", store.ScopeRead, door.TaskBoard, &api.Doc{Refuses: tasksOffDoc, Summary: "The board: its lanes with their first cards, and the next task to claim", Kind: kindTasks, Answer: reflect.TypeFor[*service.TaskBoard](),
			Query: []api.Query{{Name: "limit", Type: "integer", Description: "the cards a lane shows; 0: the default"}}}),
		api.OnConsole("POST", "/bundles/{slug}/tasks/move", store.ScopeWrite, door.TaskMove, &api.Doc{Refuses: tasksOffDoc, Summary: "A drag on the board: the transition its column means, under the lease and the version as an agent's — a refused move answers the reason beside the card as it is now", Kind: kindTasks,
			Body: reflect.TypeFor[service.MoveInput](), Answer: reflect.TypeFor[api.TaskMoveView]()}),
		api.OnConsole("GET", "/bundles/{slug}/tasks/edit", store.ScopeRead, door.TaskForm, &api.Doc{Refuses: tasksOffDoc, Summary: "The card's editor as it opens: the task's fields and the version they were read at", Kind: kindTasks, Answer: reflect.TypeFor[*service.TaskForm](),
			Query: []api.Query{{Name: "path", Type: "string", Description: "the task's path", Required: true}}}),
		api.OnConsole("POST", "/bundles/{slug}/tasks/edit", store.ScopeWrite, door.TaskEdit, &api.Doc{Refuses: tasksOffDoc, Summary: "The card's editor saved: the fields that change, a field absent staying as it is — the answer is the task as it stands", Kind: kindTasks,
			Body: reflect.TypeFor[service.TaskEdit](), Answer: reflect.TypeFor[api.TaskEditView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks", store.ScopeWrite, door.CreateTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A task created", Kind: kindTasks, Status: http.StatusCreated,
			Body: reflect.TypeFor[api.TaskCreateBody](), Answer: reflect.TypeFor[api.TaskCreatedView]()}),
		// A transition names its action in the path and the task in the body:
		// a task's path cannot be followed by a literal.
		api.OnBoth("POST", "/bundles/{slug}/tasks/claim", store.ScopeWrite, door.ClaimTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A task claimed, and the lease renewed", Kind: kindTasks, Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.ClaimView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/claim-next", store.ScopeWrite, door.ClaimNextTask, &api.Doc{Refuses: tasksOffDoc, Summary: "The next ready task claimed; task null when none is", Kind: kindTasks,
			Body: reflect.TypeFor[api.ClaimNextBody](), Answer: reflect.TypeFor[api.ClaimView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/renew", store.ScopeWrite, door.RenewTask, &api.Doc{Refuses: tasksOffDoc, Summary: "The lease of a claimed task renewed", Kind: kindTasks, Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.ClaimView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/complete", store.ScopeWrite, door.CompleteTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A claimed task completed", Kind: kindTasks, Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.TaskTransitionView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/fail", store.ScopeWrite, door.FailTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A claimed task failed, with its reason", Kind: kindTasks, Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.TaskTransitionView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/receipt", store.ScopeWrite, door.ReceiptTask, &api.Doc{Refuses: tasksOffDoc, Summary: "The addressee's receipt: seen, or declined with a reason", Kind: kindTasks, Body: reflect.TypeFor[api.TaskReceiptBody](), Answer: reflect.TypeFor[api.TaskTransitionView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/release", store.ScopeWrite, door.ReleaseTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A claimed task released; an optional handoff is left in its journal", Kind: kindTasks, Body: reflect.TypeFor[api.TaskReleaseBody](), Answer: reflect.TypeFor[api.TaskReleaseView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/cancel", store.ScopeWrite, door.CancelTask, &api.Doc{Refuses: tasksOffDoc, Summary: "An open task cancelled", Kind: kindTasks, Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.TaskTransitionView]()}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/reopen", store.ScopeWrite, door.ReopenTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A closed task reopened", Kind: kindTasks, Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.TaskTransitionView]()}),
		api.OnConsole("POST", "/bundles/{slug}/tasks/reorder", store.ScopeWrite, door.ReorderTask, &api.Doc{Refuses: tasksOffDoc, Summary: "A task moved in the board's order: the rank taken as it is, or the place before a task", Kind: kindTasks,
			Body: reflect.TypeFor[api.TaskReorderBody](), Answer: reflect.TypeFor[*service.ReorderResult]()}),
		// The journal of a task: the path is in the query and in the body.
		api.OnBoth("GET", "/bundles/{slug}/tasks/notes", store.ScopeRead, door.ListTaskNotes, &api.Doc{Refuses: tasksOffDoc, Summary: "A page of a task's journal, the newest note first", Kind: kindTasks, Answer: reflect.TypeFor[api.TaskNotesView](),
			Query: []api.Query{{Name: "path", Type: "string", Description: "the task's path", Required: true}, {Name: "before", Type: "integer", Description: "the id of the note the page follows; 0 the head"}, {Name: "limit", Type: "integer", Description: "0: the default page"}}}),
		api.OnBoth("POST", "/bundles/{slug}/tasks/notes", store.ScopeWrite, door.AddTaskNote, &api.Doc{Refuses: tasksOffDoc, Summary: "A note appended to a task's journal", Kind: kindTasks, Status: http.StatusCreated,
			Body: reflect.TypeFor[api.TaskRef](), Answer: reflect.TypeFor[api.TaskNoteView]()}),
	}
}
