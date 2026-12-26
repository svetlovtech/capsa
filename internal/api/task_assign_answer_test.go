package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The answers of the task routes carry assign — the addressee the task stands with, as a row of the listing
// names it: the create's answer and a transition's, the same writes the task tools make. A task addressed to
// nobody answers no assign.
func TestAdminTasksAnswerTheAddressee(t *testing.T) {
	svc, h, admin := adminAPI(t)
	_, err := svc.Console().AddUser(t.Context(), "cli:user", "bob", alicePassword)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)

	r := call(t, h, methodPOST, urlTasks, admin, `{"title":"For bob","assign":"BOB"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, "bob", r.obj()["assign"], "the create's answer names the addressee it stored, as the accounts are named")
	path := r.obj()["path"].(string)
	r = call(t, h, methodPOST, urlTasks, admin, `{"title":"For anyone","path":"tasks/anyone"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.NotContains(t, r.raw, `"assign"`, "a create without an addressee answers no assign")

	// A transition answers the addressee the task keeps.
	for _, route := range []string{"cancel", "reopen"} {
		r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/"+route, admin, `{"path":"`+path+`"}`)
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, "bob", r.obj()["assign"], route)
	}
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/cancel", admin, `{"path":"tasks/anyone"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.NotContains(t, r.raw, `"assign"`, "a transition of a task addressed to nobody answers no assign")
}
