package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Both HTTP doors' search take the three that narrow memory_search alone: the excluded paths — once a
// prefix — the source and the generated range, the document's own date. A value past its bound or of neither
// shape is refused with the parameter's name.
func TestBothSearchDoorsTakeTheExcludedPathsTheSourceAndTheGeneratedRange(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	// A token of both scopes walks both doors: the admin API asks admin, /api/v1 read.
	admin, _, err = svc.Tokens().CreateToken(t.Context(), "doors", "both", []string{store.ScopeRead, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	for _, c := range []struct{ path, front string }{
		{"notes/one", ""},
		{"archive/two", "sources:\n  - resource: https://example.org/two\n"},
		{"archive/three", "generated:\n  by: ann\n  at: 2026-02-02T03:04:05Z\n"},
	} {
		_, _, err := svc.PutConcept(t.Context(), tok, slugOps, c.path, "---\ntype: How-to\n"+c.front+"---\nреестр порта\n")
		require.NoError(t, err)
	}
	for _, door := range []string{"/api/admin/search", "/api/v1/search"} {
		paths := func(extra string) []string {
			r := call(t, h, methodGET, door+"?q="+url.QueryEscape("реестр порта")+"&mode=word&bundle="+slugOps+extra, admin, "")
			require.Equal(t, http.StatusOK, r.status, door+": "+r.raw)
			list, _ := r.obj()["hits"].([]any)
			out := make([]string, 0, len(list))
			for _, hit := range list {
				m, _ := hit.(map[string]any)
				path, _ := m["path"].(string)
				out = append(out, path)
			}
			return out
		}
		every := []string{"notes/one", "archive/two", "archive/three"}
		assert.ElementsMatch(t, every, paths(""), door+": the three absent")
		assert.ElementsMatch(t, []string{"notes/one"}, paths("&exclude_path_prefixes=archive/"), door+": an excluded prefix")
		assert.Equal(t, []string{"archive/three"}, paths("&exclude_path_prefixes=archive/tw&path_prefix=archive/"), door+": given once a prefix")
		assert.Equal(t, []string{"archive/two"}, paths("&source=https://example.org/"), door+": a source")
		assert.Equal(t, []string{"archive/three"}, paths("&generated_after=2026-02-02T03:04:05Z"), door+": generated since the stamp")

		for name, extra := range map[string]string{
			"an empty exclusion": "&exclude_path_prefixes=",
			"a long source":      "&source=" + strings.Repeat("s", service.MaxFilterRunes+1),
		} {
			r := call(t, h, methodGET, door+"?q=x"+extra, admin, "")
			assert.Equal(t, http.StatusBadRequest, r.status, door+": "+name)
			assert.Contains(t, r.raw, strings.SplitN(extra, "=", 2)[0][1:], door+": "+name+": the parameter is named")
			assert.NotContains(t, r.raw, strings.Repeat("s", 20), door+": "+name+": never the value")
		}
		r := call(t, h, methodGET, door+"?q=x&generated_after=yesterday", admin, "")
		assert.Equal(t, http.StatusBadRequest, r.status, door+": a bound of neither shape")
		assert.Contains(t, r.raw, "generated_after", door)
	}
}
