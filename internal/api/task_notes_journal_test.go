package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The journal route answers the notes alone: an entry of the journal is a
// concept behind the same HAS_NOTE edge, and it is no note on the route —
// with an empty text and a zero time, it would be read as one.
func TestAdminTaskNotesReadNotesAlone(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, fmt.Sprintf(`{"title":%q}`, titleFirst)).status)

	// An entry of the task's journal: a concept whose x-capsa-task names it.
	entry := "/api/admin/bundles/ops/concepts/tasks/first/01ARZ3NDEKTSV4RRFFQ69G5FAV"
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", entry, admin, `{"content":"---\ntype: TaskEntry\nstatus: draft\nx-capsa-task: /tasks/first\n---\nStep one.\n"}`).status)

	r := call(t, h, methodPOST, urlTasksNotes, admin, `{"path":"tasks/first","text":"where it stopped"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	id := r.obj()["note"].(map[string]any)["id"]

	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/first", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	notes := r.obj()["notes"].([]any)
	require.Len(t, notes, 1, "the note alone: an entry is no note")
	assert.Equal(t, "where it stopped", notes[0].(map[string]any)["text"])
	assert.Equal(t, id, notes[0].(map[string]any)["id"])
	assert.NotContains(t, r.obj(), "next_before")
}
