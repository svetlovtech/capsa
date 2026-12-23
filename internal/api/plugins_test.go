package api

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

const (
	methodPut = http.MethodPut
	// bodyTaskB creates a task at tasks/b.
	bodyTaskB = `{"title":"B","path":"tasks/b"}`
)

// pluginsAudited counts the rows of the audit log of the plugins' kinds: an action, and what its
// detail says of the plugin and of its state.
func pluginsAudited(t *testing.T, h http.Handler, admin string) map[string]int {
	t.Helper()
	r := call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	actions := map[string]int{}
	for _, e := range r.obj()["audit"].([]any) {
		m := e.(map[string]any)
		if !strings.HasPrefix(m["action"].(string), "plugin.") {
			continue
		}
		actions[m["action"].(string)]++
		assert.Equal(t, "tasks", m["path"], "the row's path is the plugin's id")
		assert.Equal(t, "admin:admin", m["actor"])
		detail := m["detail"].(map[string]any)
		assert.Equal(t, "tasks", detail["plugin"], "the row's detail is the id and the state")
		assert.Len(t, detail, 2, "identifiers and a boolean, never a text")
	}
	return actions
}

// The plugins through the admin API: what is on, turning one — its row in the audit log, none for a
// write that changes nothing — and the routes of a plugin that is off: gone from both doors and
// from the index of /api/v1, and back when it is on again.
func TestPluginsRoutes(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	task := `{"path":"tasks/a","title":"t","body":"b"}`

	// On, as nobody set it: the tasks' routes answer on both doors, and the index names them.
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks", admin, task).status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/v1/bundles/ops/tasks", writer, "").status)
	assert.Contains(t, call(t, h, methodGET, "/api/v1", writer, "").raw, `"/api/v1/bundles/{slug}/tasks"`)

	r := call(t, h, methodGET, "/api/admin/plugins", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, ok := r.obj()["plugins"].([]any)
	require.True(t, ok, r.raw)
	require.Len(t, list, len(plugin.All), "the registry's order")
	one, ok := list[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, plugin.Tasks.ID, one["id"])
	assert.Equal(t, true, one["enabled"])
	assert.Equal(t, false, one["fixed"])
	assert.Nil(t, one["changed_at"], "the console never set it")
	assert.Empty(t, pluginsAudited(t, h, admin), "a read writes no row")

	// Off, by the console's hand: the status answers, and the audit log has the row.
	r = call(t, h, methodPut, "/api/admin/plugins/tasks", admin, `{"enabled": false}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, false, r.obj()["enabled"])
	assert.Equal(t, "admin:admin", r.obj()["changed_by"])
	assert.NotNil(t, r.obj()["changed_at"])
	assert.Equal(t, map[string]int{"plugin.disable": 1}, pluginsAudited(t, h, admin))

	// Gone: 404 naming the plugin on both doors, a read and a write alike.
	for _, c := range []struct{ method, path, jwt string }{
		{methodGET, "/api/admin/bundles/ops/tasks", admin},
		{methodPOST, "/api/admin/bundles/ops/tasks", admin},
		{methodGET, "/api/v1/bundles/ops/tasks", writer},
		{methodPOST, "/api/v1/bundles/ops/tasks", writer},
	} {
		r := call(t, h, c.method, c.path, c.jwt, task)
		assert.Equal(t, http.StatusNotFound, r.status, c.path)
		assert.Contains(t, r.raw, "the tasks plugin is off", c.path)
	}
	index := call(t, h, methodGET, "/api/v1", writer, "")
	require.Equal(t, http.StatusOK, index.status, index.raw)
	for _, line := range index.obj()["routes"].([]any) {
		assert.NotContains(t, line.(map[string]any)["path"], "tasks", "the index names no line of a plugin that is off")
	}
	// The scope is asked first, as everywhere: a reader's write is 403, the scope's — not the plugin's.
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, "/api/v1/bundles/ops/tasks", reader, task).status)

	// A write that changes nothing writes no row, and answers the status.
	r = call(t, h, methodPut, "/api/admin/plugins/tasks", admin, `{"enabled": false}`)
	assert.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, false, r.obj()["enabled"])
	assert.Equal(t, map[string]int{"plugin.disable": 1}, pluginsAudited(t, h, admin))

	// On again: the routes are back, under another row.
	r = call(t, h, methodPut, "/api/admin/plugins/tasks", admin, `{"enabled": true}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, true, r.obj()["enabled"])
	assert.Equal(t, map[string]int{"plugin.disable": 1, "plugin.enable": 1}, pluginsAudited(t, h, admin))
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/v1/bundles/ops/tasks", writer, bodyTaskB).status)
}

// The refusals of the plugins' routes: the body's shape, an id no plugin has, the admin scope alone,
// the installation whole, and /api/v1 never.
func TestPluginsRoutesRefuse(t *testing.T) {
	svc, h, admin := adminAPI(t)
	_, err := svc.CreateBundle(t.Context(), "cli:test", slugOps, "", "")
	require.NoError(t, err)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	turn := func(jwt, id, body string) resp {
		return call(t, h, methodPut, "/api/admin/plugins/"+id, jwt, body)
	}
	// Any other shape is 400, before the service is asked.
	for _, body := range []string{`{}`, `{"enabled":"yes"}`, `{"enabled":1}`, `{"enabled":true,"other":1}`, ``, `{"on":true}`} {
		r := turn(admin, "tasks", body)
		assert.Equal(t, http.StatusBadRequest, r.status, body)
		assert.Equal(t, `the body is {"enabled": true} or {"enabled": false}`, r.obj()["detail"], body)
	}
	// An id no plugin has.
	r := turn(admin, "notes", `{"enabled":true}`)
	assert.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.raw, "unknown plugin")
	assert.Empty(t, pluginsAudited(t, h, admin), "a refused write writes no row")
	// The admin scope alone, and the installation whole.
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/plugins", writer, "").status)
	assert.Equal(t, http.StatusForbidden, turn(writer, "tasks", `{"enabled":false}`).status)
	// No credential is 401; a token that is not one, 403 — as every route of the admin API answers.
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/plugins", "", "").status)
	assert.Equal(t, http.StatusUnauthorized, turn("", "tasks", `{"enabled":false}`).status)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/plugins", "not-a-token", "").status)
	assert.Equal(t, http.StatusForbidden, turn("not-a-token", "tasks", `{"enabled":false}`).status)
	for _, r := range []resp{call(t, h, methodGET, "/api/admin/plugins", restricted, ""), turn(restricted, "tasks", `{"enabled":false}`)} {
		assert.Equal(t, http.StatusForbidden, r.status, r.raw)
		assert.Contains(t, r.raw, "restricted")
	}
	// /api/v1 has them never.
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/plugins", writer, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPut, "/api/v1/plugins/tasks", writer, `{"enabled":false}`).status)
	assert.True(t, svc.PluginOn(plugin.Tasks.ID), "nothing moved")
}

// A configuration that names the plugins is the whole truth: the console is answered 409 naming it,
// and the status says the plugin is fixed.
func TestPluginsFixedByConfiguration(t *testing.T) {
	svc := service.New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{Plugins: []string{}})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)

	r := call(t, mux, methodPut, "/api/admin/plugins/tasks", admin, `{"enabled": true}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Contains(t, r.raw, "CAPSA_PLUGINS")
	r = call(t, mux, methodGET, "/api/admin/plugins", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	one := r.obj()["plugins"].([]any)[0].(map[string]any)
	assert.Equal(t, true, one["fixed"])
	assert.Equal(t, false, one["enabled"], "the list names none")
	assert.False(t, svc.PluginOn(plugin.Tasks.ID))
	assert.Equal(t, http.StatusNotFound, call(t, mux, methodGET, "/api/admin/bundles/ops/tasks", admin, "").status, "off: its routes are gone")
}

// A session of the console is told the plugins that are on: the rail draws a section only when its
// plugin is among them.
func TestMeNamesThePluginsOn(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	admin := signIn(t, h, userAlice, "127.0.0.3:4000")
	me := func() resp { return get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), admin)) }
	first := me()
	require.Equal(t, http.StatusOK, first.status, first.raw)
	assert.Equal(t, []any{plugin.Tasks.ID}, first.obj()["plugins"], "in the registry's order")
	_, err := svc.SetPlugin(t.Context(), "admin:ada", plugin.Tasks.ID, false)
	require.NoError(t, err)
	off := me()
	assert.Equal(t, []any{}, off.obj()["plugins"], "none on: an empty list, not null")
	assert.NotContains(t, off.raw, "null")
}

// Through the setting itself: a configuration that names no plugin takes the tasks' routes from /api/v1 as from
// the admin API — a writer's call is 404 naming the plugin — and its index names none of their lines.
func TestPluginsOffByConfigurationLeaveV1(t *testing.T) {
	svc := service.New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{Plugins: []string{}})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)

	r := call(t, mux, methodPOST, "/api/v1/bundles/ops/tasks", writer, bodyTaskB)
	assert.Equal(t, http.StatusNotFound, r.status, r.raw)
	assert.Contains(t, r.raw, "the tasks plugin is off")
	assert.Equal(t, http.StatusNotFound, call(t, mux, methodGET, "/api/v1/bundles/ops/tasks", writer, "").status)

	r = call(t, mux, methodGET, "/api/v1", writer, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	routes, ok := r.obj()["routes"].([]any)
	require.True(t, ok)
	assert.NotEmpty(t, routes, "the index answers")
	for _, line := range routes {
		assert.NotContains(t, line.(map[string]any)["path"], "/tasks", "no line of a plugin that is off")
	}
}
