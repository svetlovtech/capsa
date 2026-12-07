package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The fixtures of the three writes of /api/v1: a concept with two headings
// to edit, a human-reviewed one that a write citing episodes must leave
// alone, and the episode the fixture remembered (f.episode), waiting in ops.

const (
	v1ContentDeploy = "---\ntype: How-to\n---\nDeploy\n\n## Rollback\n\nRun the rollback script.\n\n## Verify\n\nCheck the row counts.\n"
	v1ContentSeen   = "---\ntype: Playbook\ntitle: t\ngenerated: { by: process:x, at: 2026-01-01T00:00:00Z }\nverified: { by: human:anne, at: 2026-02-01T00:00:00Z }\n---\nBody.\n"
	v1PathDeploy    = V1Prefix + "/bundles/ops/concepts/howto/deploy"
	v1PathSeen      = V1Prefix + "/bundles/ops/concepts/runbooks/seen"
	v1PathRemember  = V1Prefix + "/bundles/ops/episodes"
)

// newV1WriteFix is newV1Fix with the two concepts: the human-reviewed one is
// put through the admin token — a verified event takes admin.
func newV1WriteFix(t *testing.T) v1Fix {
	t.Helper()
	f := newV1Fix(t)
	w, err := f.svc.Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), w, slugOps, "howto/deploy", v1ContentDeploy)
	require.NoError(t, err)
	a, err := f.svc.Authenticate(t.Context(), f.admin)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), a, slugOps, "runbooks/seen", v1ContentSeen)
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

// doorRows are the audit rows a write through /api/v1 left: the actor
// names the door.
func doorRows(rows []store.AuditEntry) []store.AuditEntry {
	var mine []store.AuditEntry
	for _, row := range rows {
		if strings.HasPrefix(row.Actor, "api:") {
			mine = append(mine, row)
		}
	}
	return mine
}

// TestV1Remember: an episode appended through the door answers 201 with its
// id, lands in the bundle's log and leaves its audit row under api:<token>.
// The refusals: an empty text 400, a malformed body 422, an unknown bundle
// 404, one outside the token's list 403, no write scope 403; the admin API
// never had the route.
func TestV1Remember(t *testing.T) {
	f := newV1WriteFix(t)
	r := call(t, f.h, http.MethodPost, v1PathRemember, f.writer, `{"text":"a note remembered through the door"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	id, ok := r.obj()["episode_id"].(float64)
	require.True(t, ok, "the id: %s", r.raw)
	assert.Greater(t, int64(id), f.episode, "a new episode, after the fixture's")
	w, err := f.svc.Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	log, err := f.svc.Episodes(t.Context(), w, slugOps, store.EpisodeFilter{}, 50)
	require.NoError(t, err)
	found := false
	for _, e := range log.Episodes {
		found = found || e.ID == int64(id)
	}
	assert.True(t, found, "the episode is in the bundle's log")
	// The fixture's own episode is in the log too, under the service's
	// name: the door's row is the one under api:<token>.
	rows := doorRows(auditRows(t, &f, "episode.remember"))
	require.Len(t, rows, 1)
	assert.Equal(t, "api:writer", rows[0].Actor)
	assert.NotContains(t, string(rows[0].Detail), "a note remembered", "identifiers only")

	assert.Equal(t, http.StatusBadRequest, call(t, f.h, http.MethodPost, v1PathRemember, f.writer, `{"text":"  "}`).status, "an empty text")
	assert.Equal(t, http.StatusUnprocessableEntity, call(t, f.h, http.MethodPost, v1PathRemember, f.writer, `{`).status, "a malformed body")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodPost, V1Prefix+"/bundles/ghost/episodes", f.writer, `{"text":"x"}`).status, "an unknown bundle: created on first use by memory_remember, not here")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodPost, V1Prefix+"/bundles/else/episodes", f.other, `{"text":"x"}`).status, "a bundle outside the token's list")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodPost, v1PathRemember, f.reader, `{"text":"x"}`).status, "no write scope")
	assert.Equal(t, http.StatusMethodNotAllowed, call(t, f.h, http.MethodPost, Prefix+"/bundles/ops/episodes", f.admin, `{"text":"x"}`).status, "not under /api/admin: only its GET is there")
	assert.Len(t, doorRows(auditRows(t, &f, "episode.remember")), 1, "a refused write leaves no row")
}

// TestV1Edit: a section replaced through the door answers the concept as
// the edit left it, and expected_version means what it means everywhere:
// absent is no check, 0 is refused on a concept that is there, n must match.
// The service's refusals keep their statuses: a task's body 400, two
// operations at once 400, a heading the body has not 404, a write that
// cites episodes on a human-reviewed concept 409.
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
	assert.Equal(t, http.StatusConflict, call(t, f.h, http.MethodPatch, v1PathSeen, f.writer,
		`{"section":"More","append":true,"content":"x","derived_from":[`+itoa(f.episode)+`]}`).status, "a human-reviewed concept is not rewritten by a write that cites episodes")

	// The door's refusals: the bundle, the scope.
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodPatch, V1Prefix+"/bundles/ghost/concepts/a", f.writer, `{`+replace+`}`).status, "an unknown bundle")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodPatch, V1Prefix+"/bundles/else/concepts/howto/x", f.other, `{`+replace+`}`).status, "a bundle outside the token's list")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodPatch, v1PathDeploy, f.reader, `{`+replace+`}`).status, "no write scope")
	assert.Equal(t, http.StatusUnprocessableEntity, call(t, f.h, http.MethodPatch, v1PathDeploy, f.writer, `{`).status, "a malformed body")

	// Two edits landed: two rows under the token's door name, identifiers only.
	rows := doorRows(auditRows(t, &f, "concept.edit"))
	require.Len(t, rows, 2, "the refused ones left no row")
	for _, row := range rows {
		assert.Equal(t, "howto/deploy", row.Path)
		assert.NotContains(t, string(row.Detail), "rollback script", "never a text")
	}
}

// TestV1Deprecate: a concept deprecated through the door answers the
// concept and stays readable; superseded_by and expected_version are query
// parameters. A deprecation needs a stored version: 0 is 400, n must match;
// one that is deprecated already changes nothing.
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

	// Without a replacement.
	r = call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ops/concepts/howto/x", f.writer, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "deprecated", r.obj()["status"])
	assert.Empty(t, r.obj()["superseded_by"])

	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ops/concepts/howto/none", f.writer, "").status, "a concept that is not there")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ghost/concepts/a", f.writer, "").status, "an unknown bundle")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/else/concepts/howto/x", f.other, "").status, "a bundle outside the token's list")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, http.MethodDelete, v1PathDeploy, f.reader, "").status, "no write scope")

	// A deprecation that changed nothing is still a write under the lane: its
	// row is there, with the two that changed something.
	rows := doorRows(auditRows(t, &f, "concept.deprecate"))
	require.Len(t, rows, 3)
	assert.Equal(t, "api:writer", rows[0].Actor)
}

// TestV1WriteIndex: a token of the write scope alone sees the three among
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
	for _, want := range []string{"POST /api/v1/bundles/{slug}/episodes", "PATCH /api/v1/bundles/{slug}/concepts/{path}", "DELETE /api/v1/bundles/{slug}/concepts/{path}"} {
		assert.Contains(t, lines, want)
	}
	_, planned := r.obj()["planned"]
	assert.False(t, planned, "nothing is planned")
}

// itoa is an episode's id in a body.
func itoa(n int64) string { return strconv.FormatInt(n, 10) }
