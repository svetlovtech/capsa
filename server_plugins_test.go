package capsa

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// The worker's passes of Tasks are the plugin's: a lease that ran out is kept while the plugin is
// off, and released at the next tick after it is on again. Once a tick the worker reads the plugins'
// rows again, so another process's word moves the held set.
func TestWorkerRunsTheTasksPassesOnlyWhileThePluginIsOn(t *testing.T) {
	st, db, _ := teststore.StoreOnDB(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
	_, tok, err := srv.svc.Tokens().CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	// A claim stores `lease_until`; the fixture moves it into the past with the server's own clock.
	ranOut := func(title string) string {
		task, err := srv.svc.TaskCreate(t.Context(), tok, "kb", service.TaskInput{Title: title})
		require.NoError(t, err)
		_, err = srv.svc.ClaimTask(t.Context(), tok, "kb", task.Path, "w")
		require.NoError(t, err)
		_, err = db.ExecContext(t.Context(), `UPDATE concepts SET lease_until = now() - interval '1 hour' WHERE key = $1`, "kb/"+task.Path)
		require.NoError(t, err)
		return task.Path
	}
	status := func(path string) string {
		got, err := srv.svc.GetConcept(t.Context(), tok, "kb", path)
		require.NoError(t, err)
		return got.Status
	}

	// Off: the list of a tick is built without the plugin's two passes — the janitor's and the ranks' — and a
	// walked tick leaves the lease where it is.
	held := ranOut("held")
	_, err = srv.svc.SetPlugin(t.Context(), "cli:test", plugin.Tasks.ID, false)
	require.NoError(t, err)
	off := passNames(srv.workerPasses(true))
	assert.NotContains(t, off, "release-expired-tasks")
	assert.NotContains(t, off, "fill-task-ranks")
	srv.tick(t.Context(), true)
	assert.Equal(t, okf.TaskInProgress, status(held), "a lease that ran out is kept while the plugin is off")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	// Another process's word: a row written behind the service is read at the next tick.
	err = st.SetPluginState(t.Context(), store.PluginState{ID: plugin.Tasks.ID, Enabled: true, ChangedAt: time.Now().UTC(), ChangedBy: "other"},
		store.AuditRow{Actor: "other", Action: store.ActionPluginEnable, Extra: map[string]any{"plugin": plugin.Tasks.ID, "enabled": true}})
	require.NoError(t, err)
	logs.waitLog(t, "tasks released whose lease ran out")
	assert.Equal(t, okf.TaskOpen, status(held), "released at the tick after the plugin is on")
	cancel()
	<-done
}

// Through the setting itself: a configuration that names no plugin builds the list of a tick without the
// plugin's two passes, as the console's hand does above — and the core's rows stand.
func TestWorkerLeavesTheTasksPassesOutByConfiguration(t *testing.T) {
	st, _, _ := teststore.StoreOnDB(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond, Plugins: []string{}}, nil)
	require.NoError(t, srv.Start(context.Background(), st, slog.New(slog.NewTextHandler(io.Discard, nil))))

	assert.False(t, srv.svc.PluginOn(plugin.Tasks.ID), "the configuration is the whole truth")
	names := passNames(srv.workerPasses(true))
	assert.NotContains(t, names, "release-expired-tasks")
	assert.NotContains(t, names, "fill-task-ranks")
	assert.NotEmpty(t, names, "the core's rows stand")
}
