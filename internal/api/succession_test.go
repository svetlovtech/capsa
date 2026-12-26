package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The succession route on both APIs: the walk over superseded_by to the current rule, behind the read scope —
// identifiers, statuses and versions only. A foreign bundle and an unknown one answer 404.
func TestSuccessionRoute(t *testing.T) {
	f := newV1Fix(t)
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.full)
	require.NoError(t, err)
	titles := map[string]string{"rules/old": "The old rule", "rules/mid": "The rule of the middle", "rules/current": "The current rule"}
	for p, title := range titles {
		_, _, err := f.svc.PutConcept(t.Context(), tok, slugOps, p, "---\ntype: Rule\ntitle: "+title+"\n---\n"+title+"\n")
		require.NoError(t, err)
	}
	// The old name was replaced twice: old names mid, mid names the current rule.
	for _, step := range [][2]string{{"rules/old", "rules/mid"}, {"rules/mid", "rules/current"}} {
		_, err := f.svc.DeprecateConcept(t.Context(), tok, slugOps, step[0], step[1])
		require.NoError(t, err)
	}

	for _, door := range []struct{ name, path, jwt string }{
		{"the admin API", "/api/admin/bundles/ops/succession/rules/old", f.admin},
		{"/api/v1, a reader", V1Prefix + "/bundles/ops/succession/rules/old", f.reader},
		{"/api/v1, read and write", V1Prefix + "/bundles/ops/succession/rules/old", f.full},
	} {
		r := call(t, f.h, methodGET, door.path, door.jwt, "")
		require.Equal(t, http.StatusOK, r.status, "%s: %s", door.name, r.raw)
		body := r.obj()
		assert.Equal(t, slugOps, body["bundle"], door.name)
		assert.Equal(t, "rules/old", body["path"], door.name)
		assert.Equal(t, "deprecated", body["status"], door.name)
		steps, ok := body["steps"].([]any)
		require.True(t, ok, door.name)
		require.Len(t, steps, 2, door.name)
		first, second := steps[0].(map[string]any), steps[1].(map[string]any)
		assert.Equal(t, "rules/mid", first["to"], door.name)
		assert.EqualValues(t, 2, first["version"], door.name, "the version of the decision as it was written")
		assert.Equal(t, "rules/current", second["to"], door.name)
		successor, ok := body["successor"].(map[string]any)
		require.True(t, ok, "%s: a successor is named: %s", door.name, r.raw)
		assert.Equal(t, "rules/current", successor["path"], door.name)
		assert.Equal(t, "stable", successor["status"], door.name)
		assert.NotContains(t, body, "stop", door.name)
		for _, step := range []map[string]any{first, second, successor} {
			assert.NotContains(t, step, "title", door.name)
		}
		for _, title := range titles {
			assert.NotContains(t, r.raw, title, door.name, "identifiers only: no title in the answer")
		}
	}

	// A current concept gains nothing: the walk does not start.
	r := call(t, f.h, methodGET, V1Prefix+"/bundles/ops/succession/rules/current", f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "current", r.obj()["stop"])
	assert.Len(t, r.obj()["steps"], 0)

	// The least scope that fits it is read.
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/succession/rules/old", f.writer, "").status, "a token without read")
	// The token's restriction: another bundle's is not found, as an unknown one; a concept not there is too.
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, V1Prefix+"/bundles/else/succession/rules/old", f.other, "").status)
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/succession/rules/old", f.other, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, "/api/admin/bundles/ghost/succession/rules/old", f.admin, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/succession/rules/never", f.reader, "").status)
}
