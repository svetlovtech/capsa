package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// unreadable is a store whose plugins' rows cannot be read while fail is set: a database that is gone, for a
// moment. Everything else is the store it wraps.
type unreadable struct {
	store.Store
	fail bool
}

func (u *unreadable) PluginStates(ctx context.Context) ([]store.PluginState, error) {
	if u.fail {
		return nil, errors.New("the database is gone")
	}
	return u.Store.PluginStates(ctx)
}

// hanging is a store whose read of the plugins' rows hangs while hang is set: it stands until its context is done
// and answers that context's error, as the driver does. Everything else is the store it wraps; reads counts the
// asks.
type hanging struct {
	store.Store
	hang  bool
	reads int
}

func (h *hanging) PluginStates(ctx context.Context) ([]store.PluginState, error) {
	h.reads++
	if h.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return h.Store.PluginStates(ctx)
}

// shortenPluginLoad makes the load's span the one given, for the test alone.
func shortenPluginLoad(t *testing.T, span time.Duration) {
	t.Helper()
	kept := pluginLoadTimeout
	pluginLoadTimeout = span
	t.Cleanup(func() { pluginLoadTimeout = kept })
}

func TestPluginsLoadAtTheFirstAsk(t *testing.T) {
	repo := teststore.Store(t)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Config{})
	require.Nil(t, svc.pluginSet.Load(), "a constructor reads no table")

	// Another process's word, written before the first ask.
	require.NoError(t, repo.SetPluginState(t.Context(), store.PluginState{ID: "tasks", Enabled: false, ChangedAt: time.Now(), ChangedBy: "admin:ada"},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionPluginDisable, Extra: map[string]any{"plugin": "tasks", "enabled": false}}))

	assert.False(t, svc.PluginOn("tasks"), "the first ask loads the table")
	assert.True(t, svc.PluginOn("tasks") == svc.GroupOn(plugin.Tasks.Group), "a group is on as its plugin is")
}

func TestPluginOnGroupOn(t *testing.T) {
	svc := New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Config{})
	assert.True(t, svc.PluginOn("tasks"), "a plugin never set is in its default")
	assert.False(t, svc.PluginOn("memory"), "a tool group no plugin owns is not a plugin")
	assert.False(t, svc.PluginOn(""), "no id")
	for _, group := range []string{"memory", "lint", "literal", "core", ""} {
		assert.True(t, svc.GroupOn(group), "a group no plugin owns is always on: %q", group)
		_, owns := svc.PluginOfGroup(group)
		assert.False(t, owns, "owned by no plugin: %q", group)
	}
	owner, owns := svc.PluginOfGroup(plugin.Tasks.Group)
	assert.True(t, owns)
	assert.Equal(t, plugin.Tasks, owner)

	_, err := svc.SetPlugin(t.Context(), "admin:ada", plugin.Tasks.ID, false)
	require.NoError(t, err)
	assert.False(t, svc.GroupOn(plugin.Tasks.Group), "the group of a plugin that is off")
}

func TestSetPlugin(t *testing.T) {
	repo := teststore.Store(t)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Config{})
	ctx := t.Context()

	// A write that changes nothing: Tasks is on by default, and no row is written.
	status, err := svc.SetPlugin(ctx, "admin:ada", plugin.Tasks.ID, true)
	require.NoError(t, err)
	assert.True(t, status.Enabled)
	assert.Nil(t, status.ChangedAt, "the console never set it")
	rows, err := repo.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, rows, "no row for a change that changes nothing")

	before := time.Now()
	status, err = svc.SetPlugin(ctx, "admin:ada", plugin.Tasks.ID, false)
	require.NoError(t, err)
	assert.Equal(t, PluginStatus{ID: "tasks", Title: plugin.Tasks.Title, Summary: plugin.Tasks.Summary, Default: true,
		Enabled: false, ChangedAt: status.ChangedAt, ChangedBy: "admin:ada", Group: plugin.Tasks.Group, Section: plugin.Tasks.Section}, status)
	require.NotNil(t, status.ChangedAt)
	assert.WithinDuration(t, before, *status.ChangedAt, time.Minute)
	assert.False(t, svc.PluginOn(plugin.Tasks.ID), "the held set moved with the write")

	states, err := repo.PluginStates(ctx)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, plugin.Tasks.ID, states[0].ID)
	assert.False(t, states[0].Enabled)
	assert.Equal(t, "admin:ada", states[0].ChangedBy)

	entries, err := repo.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1, "one row a write")
	assert.Equal(t, store.ActionPluginDisable, entries[0].Action)
	assert.Equal(t, plugin.Tasks.ID, entries[0].Path)
	assert.JSONEq(t, `{"plugin":"tasks","enabled":false}`, string(entries[0].Detail))
	changes, _, err := repo.Changes(ctx, 0, 10, nil)
	require.NoError(t, err)
	require.Len(t, changes, 1, "the feed shows it")
	assert.Equal(t, store.ActionPluginDisable, changes[0].Kind)

	// Again off: nothing changes, no row is written, and the time of the row stands.
	again, err := svc.SetPlugin(ctx, "admin:bob", plugin.Tasks.ID, false)
	require.NoError(t, err)
	assert.Equal(t, status, again)
	entries, err = repo.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "a write that changes nothing writes no row")

	// On again, in the same process.
	on, err := svc.SetPlugin(ctx, "user:bob", plugin.Tasks.ID, true)
	require.NoError(t, err)
	assert.True(t, on.Enabled)
	assert.Equal(t, "user:bob", on.ChangedBy)
	assert.True(t, svc.GroupOn(plugin.Tasks.Group))
	entries, err = repo.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, store.ActionPluginEnable, entries[1].Action)

	// An id no plugin has.
	_, err = svc.SetPlugin(ctx, "admin:ada", "memory", true)
	assert.ErrorIs(t, err, ErrUnknownPlugin)
	entries, err = repo.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "nothing was written")
}

func TestPluginsListedAndReloaded(t *testing.T) {
	repo := teststore.Store(t)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Config{})
	ctx := t.Context()

	list, err := svc.Plugins(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1, "the registry's order")
	assert.Equal(t, plugin.Tasks.ID, list[0].ID)
	assert.True(t, list[0].Enabled)
	assert.False(t, list[0].Fixed)
	assert.Nil(t, list[0].ChangedAt)

	// Another process's word: held until asked again.
	require.NoError(t, repo.SetPluginState(ctx, store.PluginState{ID: "tasks", Enabled: false, ChangedAt: time.Now(), ChangedBy: "cli:other"},
		store.AuditRow{Actor: "cli:other", Action: store.ActionPluginDisable, Extra: map[string]any{"plugin": "tasks", "enabled": false}}))
	assert.True(t, svc.PluginOn(plugin.Tasks.ID), "the held set stands")
	require.NoError(t, svc.ReloadPlugins(ctx))
	assert.False(t, svc.PluginOn(plugin.Tasks.ID), "another process's word is read")

	list, err = svc.Plugins(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.False(t, list[0].Enabled)
	require.NotNil(t, list[0].ChangedAt)
	assert.Equal(t, "cli:other", list[0].ChangedBy)
}

func TestPluginsFixedByTheConfiguration(t *testing.T) {
	repo := teststore.Store(t)
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	// The console's word, which the configuration is about to override.
	require.NoError(t, repo.SetPluginState(t.Context(), store.PluginState{ID: "tasks", Enabled: false, ChangedAt: time.Now(), ChangedBy: "admin:ada"},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionPluginDisable, Extra: map[string]any{"plugin": "tasks", "enabled": false}}))

	off := New(repo, nil, logger, Config{Plugins: []string{}})
	assert.False(t, off.PluginOn(plugin.Tasks.ID), "a list that names none")
	on := New(repo, nil, logger, Config{Plugins: []string{plugin.Tasks.ID}})
	assert.True(t, on.PluginOn(plugin.Tasks.ID), "the list is the whole truth, whatever was stored")
	free := New(repo, nil, logger, Config{})
	assert.False(t, free.PluginOn(plugin.Tasks.ID), "unset: the console's word decides")

	list, err := off.Plugins(t.Context())
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.True(t, list[0].Fixed)
	assert.False(t, list[0].Enabled)

	_, err = on.SetPlugin(t.Context(), "admin:ada", plugin.Tasks.ID, false)
	assert.ErrorIs(t, err, ErrPluginFixed)
	assert.True(t, on.PluginOn(plugin.Tasks.ID), "nothing moved")
}

func TestPluginsAFailedLoadAnswersTheDefaults(t *testing.T) {
	gone := &unreadable{Store: teststore.Store(t), fail: true}
	var log bytes.Buffer
	svc := New(gone, nil, slog.New(slog.NewTextHandler(&log, nil)), Config{})
	clock := time.Now()
	svc.now = func() time.Time { return clock }

	assert.True(t, svc.PluginOn(plugin.Tasks.ID), "a failed load answers the default")
	assert.Contains(t, log.String(), "plugins", "said once, in a warn line")
	assert.NotContains(t, log.String(), "tasks", "no plugin is named: the table was not read")

	// The table is back, but the minute of the failure has not passed: not asked again.
	gone.fail = false
	assert.True(t, svc.PluginOn(plugin.Tasks.ID))
	require.NoError(t, gone.SetPluginState(t.Context(), store.PluginState{ID: "tasks", Enabled: false, ChangedAt: time.Now(), ChangedBy: "admin:ada"},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionPluginDisable, Extra: map[string]any{"plugin": "tasks", "enabled": false}}))
	clock = clock.Add(pluginRetry + time.Second)
	assert.False(t, svc.PluginOn(plugin.Tasks.ID), "asked again after a minute")

	_, err := svc.Plugins(t.Context())
	assert.NoError(t, err, "the table is read again")
}

func TestPluginLoadTimeoutIsFiveSeconds(t *testing.T) {
	assert.Equal(t, 5*time.Second, pluginLoadTimeout, "the house's short bound")
}

func TestPluginsAHungReadIsBoundedInTime(t *testing.T) {
	gone := &hanging{Store: teststore.Store(t), hang: true}
	var log bytes.Buffer
	svc := New(gone, nil, slog.New(slog.NewTextHandler(&log, nil)), Config{})
	clock := time.Now()
	svc.now = func() time.Time { return clock }
	const span = 20 * time.Millisecond
	shortenPluginLoad(t, span)

	// The caller's context has no end of its own, as PluginOn's has none: the span is the load's. Without one the
	// load would never answer, and the test says so instead of standing with it.
	began := time.Now()
	done := make(chan error, 1)
	go func() { done <- svc.ReloadPlugins(context.Background()) }()
	var err error
	select {
	case err = <-done:
	case <-time.After(pluginRetry):
		t.Fatal("the load is held by a read that hangs: it is not bounded")
	}
	took := time.Since(began)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "the context's error, under the load's wrap")
	assert.ErrorContains(t, err, "read the plugins' rows: ", "the load's error, wrapped as its errors are")
	assert.GreaterOrEqual(t, took, span, "the read stood for the span, no less")
	assert.Equal(t, 1, gone.reads, "the table was asked once")
	assert.Contains(t, log.String(), "plugins", "said once, in a warn line")
	assert.NotContains(t, log.String(), "tasks", "no plugin is named: the table was not read")
	assert.True(t, svc.PluginOn(plugin.Tasks.ID), "a read that ran out is a failed read: the defaults answer")
	assert.Equal(t, 1, gone.reads, "and are held until the retry")

	// The table answers again: not asked before the minute has passed, asked after it.
	gone.hang = false
	require.NoError(t, gone.SetPluginState(t.Context(), store.PluginState{ID: "tasks", Enabled: false, ChangedAt: time.Now(), ChangedBy: "admin:ada"},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionPluginDisable, Extra: map[string]any{"plugin": "tasks", "enabled": false}}))
	assert.True(t, svc.PluginOn(plugin.Tasks.ID), "the defaults stand")
	assert.Equal(t, 1, gone.reads, "not asked again before the minute")
	clock = clock.Add(pluginRetry + time.Second)
	assert.False(t, svc.PluginOn(plugin.Tasks.ID), "asked again after a minute")
	assert.Equal(t, 2, gone.reads)
	assert.False(t, svc.PluginOn(plugin.Tasks.ID))
	assert.Equal(t, 2, gone.reads, "a healthy read is held: nothing is asked again until a reload")
}
