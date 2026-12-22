package api

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// logsAPI mounts the admin routes over an empty database the test writes to
// itself and keeps the service's log lines.
func logsAPI(t *testing.T) (store.Store, *service.Service, http.Handler, string, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	st := teststore.Store(t)
	svc := service.New(st, nil, slog.New(slog.NewTextHandler(logs, nil)), service.Config{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	plaintext, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	return st, svc, mux, plaintext, logs
}

func logQuery(t *testing.T, st store.Store, tool, mode, query string) {
	t.Helper()
	require.NoError(t, st.QueryLog(t.Context(), "", tool, query, "", mode, 7*time.Millisecond, 3, nil, nil, nil))
}

func queriesOf(t *testing.T, v any) []string {
	t.Helper()
	rows := rowsOf(t, v)
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i], _ = row["query"].(string)
	}
	return out
}

// The query log is paged newest first from a cursor and filtered by tool
// and by mode; one row is read by its id. It carries no bundle, so nothing
// filters by one, and it stays the whole installation's.
func TestAdminQueriesFiltered(t *testing.T) {
	st, svc, h, admin, _ := logsAPI(t)
	logQuery(t, st, "memory_search", "vector", "first")
	logQuery(t, st, "memory_get", "id", "second")
	logQuery(t, st, "memory_search", "vector+rerank", "third")

	r := call(t, h, methodGET, "/api/admin/queries?limit=2", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Equal(t, []string{"third", "second"}, queriesOf(t, body["queries"]), "newest first")
	assert.Equal(t, true, body["has_more"])
	rows := rowsOf(t, body["queries"])
	assert.Equal(t, "memory_search", rows[0]["tool"])
	assert.Equal(t, "vector+rerank", rows[0]["mode"])
	assert.InDelta(t, float64(7), rows[0]["latency_ms"], 0)
	assert.InDelta(t, float64(3), rows[0]["results"], 0)
	assert.Contains(t, rows[0], "id")
	assert.Contains(t, rows[0], "created_at")
	third := num(t, rows[0]["id"])
	next := num(t, body["next"])

	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/queries?limit=2&before=%d", next), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	assert.Equal(t, []string{"first"}, queriesOf(t, body["queries"]), "the page below the cursor")
	assert.Equal(t, false, body["has_more"])
	assert.InDelta(t, float64(0), body["next"], 0, "the end of the log")

	for name, tc := range map[string]struct{ query, want string }{
		"by tool":       {"tool=memory_search", "third,first"},
		"by mode":       {"mode=vector", "first"},
		"a joined mode": {"mode=vector%2Brerank", "third"},
		"by both":       {"tool=memory_get&mode=id", "second"},
		"nobody's":      {"tool=nobody", ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodGET, "/api/admin/queries?"+tc.query, admin, "")
			require.Equal(t, http.StatusOK, r.status, r.raw)
			got := queriesOf(t, r.obj()["queries"])
			assert.Empty(t, r.obj()["next"], "a filtered page that ends has no cursor")
			if tc.want == "" {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, tc.want, strings.Join(got, ","))
		})
	}

	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/queries/%d", third), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "third", r.obj()["query"])
	assert.Equal(t, "vector+rerank", r.obj()["mode"])

	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", slugOps, "", "")
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "restricted", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		path, bearer string
		want         int
	}{
		detailCursorNotANumber:     {"/api/admin/queries?before=x", admin, http.StatusBadRequest},
		"a row that is not there":  {"/api/admin/queries/999999", admin, http.StatusNotFound},
		"an id that is no number":  {"/api/admin/queries/x", admin, http.StatusBadRequest},
		caseReadToken:              {"/api/admin/queries", reader, http.StatusForbidden},
		"a restricted admin token": {"/api/admin/queries", restricted, http.StatusForbidden},
		"a restricted token's row": {fmt.Sprintf("/api/admin/queries/%d", third), restricted, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, call(t, h, methodGET, tc.path, tc.bearer, "").status)
		})
	}
}

// A query is content: it is on the screen's answer, never in a log line.
// The import's own line proves the capture works.
func TestAdminQueriesLogsNoQuery(t *testing.T) {
	const secret = "the-log-keeps-this-to-the-screen-9c4d1a"
	st, svc, h, admin, logs := logsAPI(t)
	logQuery(t, st, "memory_search", "vector", secret)
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.md"), []byte(fmt.Sprintf(feedNote, "a note")), 0o644))
	_, err := svc.ImportBundle(t.Context(), "import", root, slugOps, false, false)
	require.NoError(t, err)
	require.Contains(t, logs.String(), "capsa: bundle imported", "the service's lines are captured")

	r := call(t, h, methodGET, "/api/admin/queries?tool=memory_search", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows := rowsOf(t, r.obj()["queries"])
	require.Len(t, rows, 1, "the query is on the screen's answer")
	id := num(t, rows[0]["id"])
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, fmt.Sprintf("/api/admin/queries/%d", id), admin, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/queries?mode=vector&before=1", admin, "").status)
	assert.NotContains(t, logs.String(), secret)
	assert.NotContains(t, logs.String(), admin, "nor a token")
}
