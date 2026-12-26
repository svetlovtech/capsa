package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The files of the curator's routes: a document to confirm, and two that duplicate each other.
const (
	curatorFile    = "---\ntype: How-to\ntitle: Deploy\ndescription: How to deploy\n---\nSteps here.\n"
	curatorStale   = "---\ntype: How-to\ntitle: Old\nstale_after: 2020-01-01\n---\nOld steps.\n"
	curatorKeep    = "---\ntype: Note\ntitle: Restore\n---\nKept text.\n"
	curatorDrop    = "---\ntype: Note\ntitle: Restore old\n---\nOld intro.\n\n# Checks\n\n- [x] one\n"
	curatorPath    = "howto/deploy"
	curatorOldPath = "howto/old"
	curatorKeepPth = "runbooks/restore"
	curatorDropPth = "notes/restore-old"
	curatorBase    = "/api/admin/bundles/" + slugOps
)

// seedCurator stores the files of the curator's routes and answers the admin's token.
func seedCurator(t *testing.T, svc *service.Service, jwt string) *store.Token {
	t.Helper()
	admin, err := svc.Tokens().Authenticate(t.Context(), jwt)
	require.NoError(t, err)
	for p, file := range map[string]string{curatorPath: curatorFile, curatorOldPath: curatorStale, curatorKeepPth: curatorKeep, curatorDropPth: curatorDrop} {
		_, _, err := svc.PutConcept(t.Context(), admin, slugOps, p, file)
		require.NoError(t, err)
	}
	return admin
}

// curatorSession is the cookie of an administrator's session.
func curatorSession(t *testing.T, h http.Handler, svc *service.Service) string {
	t.Helper()
	add(t, svc, userAlice)
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	return sessionCookie(t, rec).Value
}

// A confirmation through the admin API: the session's cookie and a bearer with the admin scope both reach it, the
// event names the login, and the answer is the concept — its version grown, its tier human-reviewed, a stale
// document renewed for a year. The same login the same day is the same success, whatever version is named.
func TestCuratorVerifyRoute(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	seedCurator(t, svc, jwt)
	cookie := curatorSession(t, h, svc)

	r := get(t, h, carrying(from(t, http.MethodPost, curatorBase+"/verify/"+curatorPath, "{}"), cookie))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, float64(2), r.obj()["version"])
	assert.Equal(t, "human-reviewed", r.obj()["trust_tier"])
	assert.Contains(t, r.obj()["content"], "verified:")
	assert.Contains(t, r.obj()["content"], "by: human:alice", "the event names the console's login")
	assert.Contains(t, r.obj()["content"], "Steps here.\n", "the text stands")

	// Again the same day by the same login: no second event, whatever version is named.
	r = get(t, h, carrying(from(t, http.MethodPost, curatorBase+"/verify/"+curatorPath, `{"expected_version":99}`), cookie))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, float64(2), r.obj()["version"])
	assert.Equal(t, 1, countSubstrings(r.obj()["content"].(string), "by: human:alice"))

	// A bearer with the admin scope, on a stale document: renewed for a year, under the bearer's name.
	r = call(t, h, methodPOST, curatorBase+"/verify/"+curatorOldPath, jwt, `{"expected_version":1}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "human-reviewed", r.obj()["trust_tier"])
	assert.Equal(t, false, r.obj()["stale"])
	require.NotNil(t, r.obj()["stale_after"])
	assert.Contains(t, r.obj()["content"], "by: human:admin", "a bearer confirms under its own name")

	// A write under the admin scope is audited under the door and the name.
	r = call(t, h, methodGET, "/api/admin/audit?limit=50", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	found := false
	for _, row := range r.obj()["audit"].([]any) {
		m := row.(map[string]any)
		if m["action"] == "concept.verify" && m["path"] == curatorOldPath {
			found = true
			assert.Equal(t, "admin:admin", m["actor"])
		}
	}
	assert.True(t, found, "the audit log lists the confirmation")
}

// countSubstrings counts how many times part stands in s.
func countSubstrings(s, part string) int {
	n := 0
	for i := 0; i+len(part) <= len(s); i++ {
		if s[i:i+len(part)] == part {
			n++
		}
	}
	return n
}

// The gate and the refusals of a confirmation: no credential is 401, a read or a write bearer is 403, a member's
// session is 403, a restricted bearer reaches its bundles alone and a foreign one is as unknown, a version that moved
// is 409, a 0 is 400, a Task is 400, a path that is not there is 404.
func TestCuratorVerifyRefused(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	seedCurator(t, svc, jwt)
	path := curatorBase + "/verify/" + curatorPath
	for _, scopes := range [][]string{{store.ScopeRead}, {store.ScopeWrite, store.ScopeRead}} {
		plain, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "weak-"+scopes[0], scopes, nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, path, plain, "{}").status, scopes)
	}
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodPOST, path, "", "{}").status)
	_, err := svc.Console().AddUserAs(t.Context(), "cli", "bob", alicePassword, service.RoleUser, []string{slugOps})
	require.NoError(t, err)
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", `{"login":"bob","password":"a password long enough"}`))
	require.Equal(t, http.StatusNoContent, rec.Code)
	r := get(t, h, carrying(from(t, http.MethodPost, path, "{}"), sessionCookie(t, rec).Value))
	assert.Equal(t, http.StatusForbidden, r.status, "a member's session")

	plain, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "curator", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodPOST, path, plain, "{}").status, "its own bundle")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/ghost/verify/"+curatorPath, plain, "{}").status, "a foreign bundle is as unknown")

	admin, err := svc.Tokens().Authenticate(t.Context(), jwt)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), admin, slugOps, "tasks/t", "---\ntype: Task\ntitle: A task\nstatus: open\n---\nDo it.\n")
	require.NoError(t, err)
	cases := []struct {
		name, path, body string
		status           int
	}{
		{"a version that moved", curatorBase + "/verify/" + curatorKeepPth, `{"expected_version":7}`, http.StatusConflict},
		{"a version of 0", curatorBase + "/verify/" + curatorKeepPth, `{"expected_version":0}`, http.StatusBadRequest},
		{"a task", curatorBase + "/verify/tasks/t", `{}`, http.StatusBadRequest},
		{"a path that is not there", curatorBase + "/verify/howto/ghost", `{}`, http.StatusNotFound},
		{"an unknown bundle", "/api/admin/bundles/ghost/verify/" + curatorPath, `{}`, http.StatusNotFound},
		{"a malformed body", curatorBase + "/verify/" + curatorKeepPth, `{`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := call(t, h, methodPOST, c.path, jwt, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
		})
	}
	// Nothing was written by the refusals.
	assert.Equal(t, float64(1), call(t, h, methodGET, curatorBase+"/concepts/"+curatorKeepPth, jwt, "").obj()["version"])
}

// A merge through the admin API: the body names the kept path and its version, the answer is the service's, the
// dropped document is deprecated naming the kept one; a path named twice is 400, a write bearer is 403, and a
// restricted bearer reaches its bundles alone.
func TestCuratorMergeRoute(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	seedCurator(t, svc, jwt)
	cookie := curatorSession(t, h, svc)
	path := curatorBase + "/merge/" + curatorDropPth

	r := get(t, h, carrying(from(t, http.MethodPost, path, `{"keep":"`+curatorKeepPth+`","expected_version":1}`), cookie))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, slugOps, r.obj()["bundle"])
	assert.Equal(t, curatorKeepPth, r.obj()["keep"])
	assert.Equal(t, curatorDropPth, r.obj()["drop"])
	assert.Equal(t, float64(2), r.obj()["version"])
	assert.Equal(t, float64(2), r.obj()["sections"], "the preamble and the section")
	dropped := call(t, h, methodGET, curatorBase+"/concepts/"+curatorDropPth, jwt, "")
	require.Equal(t, http.StatusOK, dropped.status, dropped.raw)
	assert.Equal(t, "deprecated", dropped.obj()["status"])
	assert.Equal(t, "/"+curatorKeepPth+".md", dropped.obj()["superseded_by"])

	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, path, jwt, `{"keep":"`+curatorDropPth+`"}`).status, "a path named twice")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, curatorBase+"/merge/howto/ghost", jwt, `{"keep":"`+curatorKeepPth+`"}`).status)
	plain, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite, store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, path, plain, `{"keep":"`+curatorKeepPth+`"}`).status, "the door is the admin's in this step")
	curator, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "curator", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), mustToken(t, svc, jwt), slugOps, "notes/again", "---\ntype: Note\n---\nAgain.\n\n# More\n\nmore\n")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodPOST, curatorBase+"/merge/notes/again", curator, `{"keep":"`+curatorKeepPth+`","expected_version":2}`).status, "its own bundle")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/ghost/merge/"+curatorDropPth, curator, `{"keep":"x"}`).status)
}

// mustToken is the token a plaintext authenticates.
func mustToken(t *testing.T, svc *service.Service, plaintext string) *store.Token {
	t.Helper()
	tok, err := svc.Tokens().Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	return tok
}

// The curator's two routes are the admin API's alone: /api/v1's document names them never, and the table builds
// them under /api/admin alone — an adminOnly line, as the review's mark is.
func TestCuratorRoutesAreTheAdminAPIsAlone(t *testing.T) {
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(mustDocument(t), &doc))
	paths := doc["paths"].(map[string]any)
	for _, kind := range []string{"verify", "merge"} {
		assert.Nil(t, paths["/api/v1/bundles/{slug}/"+kind+"/{path}"], kind)
	}
	seen := map[string]bool{}
	for _, rt := range (&Handler{}).routes() {
		for _, kind := range []string{"verify", "merge"} {
			if rt.method == http.MethodPost && rt.pattern == "/bundles/{slug}/"+kind+"/{path...}" {
				seen[kind] = rt.admin && !rt.v1 && rt.scope == "" // an adminOnly line: the admin scope by the gate alone
			}
		}
	}
	assert.Equal(t, map[string]bool{"verify": true, "merge": true}, seen)
}
