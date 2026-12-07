package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The hygiene route on both doors: where the mess of a stored bundle is,
// behind the read scope — counts and identifiers only. A foreign bundle and
// an unknown one answer 404.
func TestHygieneRoute(t *testing.T) {
	f := newV1Fix(t)
	for _, door := range []struct{ name, path, jwt string }{
		{"the admin API", "/api/admin/bundles/ops/hygiene", f.admin},
		{"/api/v1, a reader", V1Prefix + "/bundles/ops/hygiene", f.reader},
		{"/api/v1, read and write", V1Prefix + "/bundles/ops/hygiene", f.full},
	} {
		r := call(t, f.h, methodGET, door.path, door.jwt, "")
		require.Equal(t, http.StatusOK, r.status, "%s: %s", door.name, r.raw)
		body := r.obj()
		assert.Equal(t, slugOps, body["bundle"], door.name)
		assert.EqualValues(t, 2, body["concepts"], door.name)
		assert.EqualValues(t, 1, body["current"], door.name, "a task is not current knowledge")
		assert.EqualValues(t, 1, body["islands"], door.name, "the how-to; a task never is one")
		assert.EqualValues(t, 2, body["no_description"], door.name, "the how-to and the task")
		backlog, _ := body["backlog"].(map[string]any)
		assert.EqualValues(t, 1, backlog["episodes_waiting"], door.name)
		assert.Contains(t, backlog, "oldest_at", door.name)
		assert.Len(t, body["by_folder"].([]any), 2, door.name)
		assert.Len(t, body["by_type"].([]any), 2, door.name)
		assert.Len(t, body["by_writer"].([]any), 1, door.name)
		assert.NotContains(t, r.raw, "Шаг один", door.name, "counts only: no body in the answer")
	}

	// The least scope that fits it is read.
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/hygiene", f.writer, "").status, "a token without read")
	// The token's restriction: another bundle's is not found; its own answers.
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, V1Prefix+"/bundles/else/hygiene", f.other, "").status)
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/hygiene", f.other, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, "/api/admin/bundles/ghost/hygiene", f.admin, "").status)
}
