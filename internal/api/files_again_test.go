package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/service"
)

// The same file put again over a Document that stands without its source is a change, and the door names it by
// its version: the Document was stored through the door in another bundle and imported here from its file
// alone, without files/<sha256>. Over a Document that holds its source the same file again is no change, as
// it was.
func TestPutFileAgainOverADocumentWithoutItsSource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		held    bool
		version float64
	}{
		{name: "a Document holding its source", held: true, version: 1},
		{name: "a Document whose source the store does not hold", version: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFileFix(t, &service.Config{})
			require.Equal(t, http.StatusCreated, call(t, f.h, http.MethodPost, "/api/admin/bundles", f.admin, `{"slug":"beta","title":"beta"}`).status)
			const content = "# Run book\n\nRestart the worker first.\n"
			put := func(slug string) map[string]any {
				status, _, raw := serve(f.h, fileRequest(http.MethodPut, V1Prefix+"/bundles/"+slug+"/files/run.txt", f.write, strings.NewReader(content), int64(len(content)), "text/plain"))
				require.Equal(t, http.StatusCreated, status, raw)
				return objOf(t, raw)
			}
			if tc.held {
				assert.EqualValues(t, 1, put("ops")["version"])
			} else {
				put("beta")
				// beta's Document, as the store holds it, in a directory without files/<sha256>.
				c := call(t, f.h, http.MethodGet, "/api/admin/bundles/beta/concepts/run", f.admin, "")
				require.Equal(t, http.StatusOK, c.status, c.raw)
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, "run.md"), []byte(objOf(t, c.raw)["content"].(string)), 0o600))
				st, err := f.svc.ImportBundle(t.Context(), "import", dir, "ops", false, false)
				require.NoError(t, err)
				require.Equal(t, 1, st.SourcesMissing, "the Document stands without its source")
			}

			assert.EqualValues(t, tc.version, put("ops")["version"], "the version the door answers")
		})
	}
}
