package api

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The admin API's search takes the updated range as memory_search does: a concept is kept by the time of
// its last write — what was written since the cut alone, and what was written before it alone. The sleeps
// only widen the gaps a slow machine keeps.
func TestAdminSearchTakesTheUpdatedRange(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, c := range []struct{ slug, path, body string }{
		{slugOps, pathDeploy, "Деплой canary first"},
		{slugBeta, pathDeploy, "canary in beta too"},
	} {
		_, _, err := svc.PutConcept(t.Context(), tok, c.slug, c.path, "---\ntype: How-to\n---\n"+c.body+"\n")
		require.NoError(t, err)
	}
	paths := func(extra string) []string {
		r := call(t, h, methodGET, "/api/admin/search?q=canary&mode=word"+extra, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		list, _ := r.obj()["hits"].([]any)
		out := make([]string, 0, len(list))
		for _, hit := range list {
			m, _ := hit.(map[string]any)
			path, _ := m["path"].(string)
			out = append(out, path)
		}
		return out
	}
	earlier := []string{pathDeploy, pathDeploy}

	assert.ElementsMatch(t, earlier, paths(""), "no bound: the two, one path in each bundle")

	time.Sleep(3 * time.Millisecond)
	cut := time.Now().UTC().Truncate(time.Millisecond)
	time.Sleep(2 * time.Millisecond)
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, "howto/rollback", "---\ntype: How-to\n---\nRollback canary\n")
	require.NoError(t, err)

	// The cut is a stamp; the route reads it as the tool does.
	cutText := url.QueryEscape(cut.Format(time.RFC3339Nano))
	assert.Equal(t, []string{"howto/rollback"}, paths("&updated_after="+cutText), "since the cut alone")
	assert.ElementsMatch(t, earlier, paths("&updated_before="+cutText), "before the cut alone")
}
