package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The fixtures of the writes of /api/v1: a concept with two headings to
// edit, in ops.

const (
	v1ContentDeploy = "---\ntype: How-to\n---\nDeploy\n\n## Rollback\n\nRun the rollback script.\n\n## Verify\n\nCheck the row counts.\n"
	v1PathDeploy    = V1Prefix + "/bundles/ops/concepts/howto/deploy"
)

// newV1WriteFix is newV1Fix with the concept to edit, put through the write
// token.
func newV1WriteFix(t *testing.T) v1Fix {
	t.Helper()
	f := newV1Fix(t)
	w, err := f.svc.Tokens().Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), w, slugOps, "howto/deploy", v1ContentDeploy)
	require.NoError(t, err)
	return f
}

// auditRows are the audit log's rows of one action.
func auditRows(t *testing.T, f *v1Fix, action string) []store.AuditEntry {
	t.Helper()
	page, err := f.svc.AuditSince(t.Context(), 0, 200)
	require.NoError(t, err)
	var rows []store.AuditEntry
	for _, row := range page.Audit {
		if row.Action == action {
			rows = append(rows, row)
		}
	}
	return rows
}

// doorRows are the audit rows a write through /api/v1 left, the actor naming the API.
func doorRows(rows []store.AuditEntry) []store.AuditEntry {
	var mine []store.AuditEntry
	for _, row := range rows {
		if strings.HasPrefix(row.Actor, "api:") {
			mine = append(mine, row)
		}
	}
	return mine
}

// TestV1Edit pins the edit of /api/v1: the concept as the edit left it, expected_version as
// everywhere, and the service's refusals with their statuses: 400, 400, 404 and 409.
func TestV1Edit(t *testing.T) {
	f := newV1WriteFix(t)
	replace := `"section":"Rollback","content":"Run the rollback script, then verify."`
	r := call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{`+replace+`}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "replace", r.obj()["op"])
	assert.EqualValues(t, 2, r.obj()["version"])
	assert.EqualValues(t, true, r.obj()["changed"], "a replace writes a version")
	assert.Equal(t, "stable", r.obj()["status"])

	assert.Equal(t, http.StatusConflict, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{`+replace+`,"expected_version":0}`).status, "0 creates only: refused on a concept that is there")
	r = call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{"section":"Notes","append":true,"content":"A note appended.","expected_version":2}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.EqualValues(t, 3, r.obj()["version"], "the version the caller expected")
	assert.Equal(t, "append", r.obj()["op"])
	assert.Equal(t, http.StatusConflict, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{`+replace+`,"expected_version":7}`).status, "n must match")
	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{`+replace+`,"expected_version":-1}`).status, "a negative version is no version")

	// The service's refusals.
	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodPatch, V1Prefix+"/bundles/ops/concepts/tasks/first", f.writer, `{`+replace+`}`).status, "a task's body is the task tools'")
	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{"section":"Verify","delete":true,"rename":"Checks"}`).status, "two operations at once")
	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{"section":"Verify","delete":true,"content":"x"}`).status, "a delete takes no content")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{"section":"Nowhere","content":"x"}`).status, "a heading the body has not")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodPatch, V1Prefix+"/bundles/ops/concepts/howto/none", f.writer, `{`+replace+`}`).status, "a concept that is not there")

	// /api/v1's refusals: the bundle, the scope.
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodPatch, V1Prefix+"/bundles/ghost/concepts/a", f.writer, `{`+replace+`}`).status, "an unknown bundle")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodPatch, V1Prefix+"/bundles/else/concepts/howto/x", f.other, `{`+replace+`}`).status, "a bundle outside the token's list")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodPatch, v1PathDeploy, f.reader, `{`+replace+`}`).status, "no write scope")
	assert.Equal(t, http.StatusUnprocessableEntity, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{`).status, "a malformed body")

	// Two edits landed: two rows under the token's name as this API writes it, identifiers only.
	rows := doorRows(auditRows(t, &f, "concept.edit"))
	require.Len(t, rows, 2, "the refused ones left no row")
	for _, row := range rows {
		assert.Equal(t, "howto/deploy", row.Path)
		assert.NotContains(t, string(row.Detail), "rollback script", "never a text")
	}
}

// TestV1Deprecate pins the deprecation of /api/v1: the concept stays readable, superseded_by and
// expected_version are query parameters, 0 is 400 and n must match.
func TestV1Deprecate(t *testing.T) {
	f := newV1WriteFix(t)
	r := call(t, f.h, http.MethodDelete, v1PathDeploy+"?superseded_by=howto/x", f.writer, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "deprecated", r.obj()["status"])
	assert.Equal(t, "/howto/x.md", r.obj()["superseded_by"], "the service's shape: a path, with its extension")
	assert.EqualValues(t, 2, r.obj()["version"])
	assert.EqualValues(t, true, r.obj()["changed"])

	// Still readable, deprecated, through the read scope.
	g := call(t, f.h, http.MethodGet, v1PathDeploy, f.reader, "")
	require.Equal(t, http.StatusOK, g.status, g.raw)
	assert.Equal(t, "deprecated", g.obj()["status"])
	assert.Equal(t, "/howto/x.md", g.obj()["superseded_by"])

	r = call(t, f.h, http.MethodDelete, v1PathDeploy+"?superseded_by=howto/x&expected_version=2", f.writer, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	_, changed := r.obj()["changed"]
	assert.False(t, changed, "deprecated already: a success that changes nothing; the view carries changed only when it did")
	assert.EqualValues(t, 2, r.obj()["version"])

	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodDelete, v1PathDeploy+"?expected_version=0", f.writer, "").status, "a deprecation needs a stored version")
	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodDelete, v1PathDeploy+"?expected_version=x", f.writer, "").status, "a version that is not a number")
	assert.Equal(t, http.StatusConflict, call(t, f.h, http.MethodDelete, v1PathDeploy+"?expected_version=7", f.writer, "").status, "n must match")

	// Without a replacement: the parameter is there, its value empty.
	r = call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ops/concepts/howto/x?superseded_by=", f.writer, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "deprecated", r.obj()["status"])
	assert.Empty(t, r.obj()["superseded_by"])

	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ops/concepts/howto/none?superseded_by=", f.writer, "").status, "a concept that is not there")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ghost/concepts/a?superseded_by=", f.writer, "").status, "an unknown bundle")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/else/concepts/howto/x?superseded_by=", f.other, "").status, "a bundle outside the token's list")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodDelete, v1PathDeploy, f.reader, "").status, "no write scope")

	// A deprecation that changed nothing is still a write: its row is there, with the two that changed
	// something.
	rows := doorRows(auditRows(t, &f, "concept.deprecate"))
	require.Len(t, rows, 3)
	assert.Equal(t, "api:writer", rows[0].Actor)

	// Without the parameter the route is the trash: 204 and no body, and the concept answers 404 from then on,
	// with its own row.
	gone := call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ops/concepts/howto/x", f.writer, "")
	require.Equal(t, http.StatusNoContent, gone.status, gone.raw)
	assert.Empty(t, gone.raw)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodGet, V1Prefix+"/bundles/ops/concepts/howto/x", f.reader, "").status, "in the trash")
	require.Len(t, doorRows(auditRows(t, &f, "concept.delete")), 1)
}

// TestV1WriteIndex: a token of the write scope alone sees the two among
// the routes it may call, and nothing is planned.
func TestV1WriteIndex(t *testing.T) {
	f := newV1Fix(t)
	r := call(t, f.h, http.MethodGet, V1Prefix, f.writer, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	routes, _ := r.obj()["routes"].([]any)
	lines := make([]string, 0, len(routes))
	for _, line := range routes {
		m := line.(map[string]any)
		lines = append(lines, m["method"].(string)+" "+m["path"].(string))
	}
	for _, want := range []string{"PATCH /api/v1/bundles/{slug}/concepts/{path}", "DELETE /api/v1/bundles/{slug}/concepts/{path}"} {
		assert.Contains(t, lines, want)
	}
	_, planned := r.obj()["planned"]
	assert.False(t, planned, "nothing is planned")
}
