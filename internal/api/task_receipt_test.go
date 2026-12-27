package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The receipt route carries the addressee's answer to an assign in the shape of the other transitions — seen, or
// declined with a reason — and answers the receipt as the task_update tool does; another account's token and the
// installation's are refused with 403 and nothing is written; a body without a receipt is 400.
func TestAdminTasksCarryTheReceipt(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	// A bearer of the installation that reads and writes too — the admin door's own token is the admin scope alone.
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	for _, login := range []string{"bob", "ada"} {
		_, err = svc.Console().AddUserAs(t.Context(), "cli:user", login, alicePassword, service.RoleUser, []string{slugOps})
		require.NoError(t, err)
	}
	bobs, _, err := svc.Tokens().MintToken(t.Context(), nil, "cli:user", &service.MintRequest{For: "bob", Name: "bobs", Scopes: []string{store.ScopeRead, store.ScopeWrite}})
	require.NoError(t, err)
	adas, _, err := svc.Tokens().MintToken(t.Context(), nil, "cli:user", &service.MintRequest{For: "ada", Name: "adas", Scopes: []string{store.ScopeRead, store.ScopeWrite}})
	require.NoError(t, err)
	r := call(t, h, methodPOST, urlTasks, admin, `{"title":"For bob","assign":"bob"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	path := r.obj()["path"].(string)

	// The admin door: a body without a receipt is 400, and the installation's token is not the addressee — a
	// member's session reaches this door as every task's route does; the bearer of an account is the HTTP API's.
	const adminRoute = "/api/admin/bundles/ops/tasks/receipt"
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, adminRoute, writer, `{"path":"`+path+`"}`).status, "a body without a receipt")
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, adminRoute, writer, `{"path":"`+path+`","receipt":"seen"}`).status, "the installation's token")
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, adminRoute, writer, `{"path":"`+path+`","receipt":"declined"}`).status, "a decline without a reason")

	// The HTTP API: the addressee's bearer answers in the shape of the other transitions; another account's
	// token is refused and nothing is written.
	const route = "/api/v1/bundles/ops/tasks/receipt"
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, route, adas, `{"path":"`+path+`","receipt":"seen"}`).status, "another account's token")
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, route, writer, `{"path":"`+path+`","receipt":"seen"}`).status, "the installation's token")
	r = call(t, h, methodPOST, route, bobs, `{"path":"`+path+`","receipt":"seen"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "seen", r.obj()["receipt"], "the answer carries the receipt, as the tool's does")
	assert.Equal(t, "bob", r.obj()["assign"], "and the addressee")
	assert.NotContains(t, r.raw, `"receipt_reason"`, "a seen carries no reason")

	r = call(t, h, methodPOST, route, bobs, `{"path":"`+path+`","receipt":"declined","reason":"no time before Friday"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "declined", r.obj()["receipt"])
	assert.Equal(t, "no time before Friday", r.obj()["receipt_reason"])
	assert.Equal(t, "open", r.obj()["status"], "the status is not the receipt's to move")

	// The listing's row carries it, where the assigner reads the answer.
	r = call(t, h, methodGET, urlTasks+"?status=all", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Contains(t, r.raw, `"receipt":"declined","receipt_reason":"no time before Friday"`)
}
