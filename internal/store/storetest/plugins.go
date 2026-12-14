package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// pluginAction is the audit action of a hand turning a plugin.
func pluginAction(on bool) string {
	if on {
		return store.ActionPluginEnable
	}
	return store.ActionPluginDisable
}

// assertState holds a row to what was written: the instant read back is the instant written, in the server's
// own zone.
func assertState(t *testing.T, want, got store.PluginState) {
	t.Helper()
	assert.Equal(t, want.ID, got.ID)
	assert.Equal(t, want.Enabled, got.Enabled)
	assert.Equal(t, want.ChangedBy, got.ChangedBy)
	assert.True(t, want.ChangedAt.Equal(got.ChangedAt), "the instant written, %s, is the instant read, %s", want.ChangedAt, got.ChangedAt)
}

// Plugins is the suite of the plugins' state through the store: a row is written with its audit row in one
// transaction, read back by id, written over, and shown in the feed.
func Plugins(t *testing.T, newStore Factory) {
	t.Helper()

	set := func(t *testing.T, r store.Store, id string, on bool, by string, at time.Time) error {
		t.Helper()
		return r.SetPluginState(t.Context(), store.PluginState{ID: id, Enabled: on, ChangedAt: at, ChangedBy: by},
			store.AuditRow{Actor: by, Action: pluginAction(on), Extra: map[string]any{"plugin": id, "enabled": on}})
	}

	t.Run("a plugin's row stands as written, its audit row with it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		states, err := r.PluginStates(ctx)
		require.NoError(t, err)
		assert.Empty(t, states, "no plugin is set until a hand sets one")

		at := time.Date(2026, 12, 14, 15, 48, 0, 0, time.UTC)
		require.NoError(t, set(t, r, "tasks", false, "admin:ada", at))
		require.NoError(t, set(t, r, "other", true, "api:agent", at))

		states, err = r.PluginStates(ctx)
		require.NoError(t, err)
		require.Len(t, states, 2, "every row, by id")
		assertState(t, store.PluginState{ID: "other", Enabled: true, ChangedAt: at, ChangedBy: "api:agent"}, states[0])
		assertState(t, store.PluginState{ID: "tasks", Enabled: false, ChangedAt: at, ChangedBy: "admin:ada"}, states[1])

		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		require.Len(t, entries, 2, "each write carries one row, and no other write does")
		assert.Equal(t, store.ActionPluginDisable, entries[0].Action)
		assert.Equal(t, "tasks", entries[0].Path, "the row's path is the plugin's id")
		assert.Equal(t, "admin:ada", entries[0].Actor)
		assert.JSONEq(t, `{"plugin":"tasks","enabled":false}`, string(entries[0].Detail), "an identifier and a boolean")
		assert.Equal(t, store.ActionPluginEnable, entries[1].Action)
		assert.Equal(t, "other", entries[1].Path)
		assert.JSONEq(t, `{"plugin":"other","enabled":true}`, string(entries[1].Detail))

		// The feed shows both.
		changes, _, err := r.Changes(ctx, 0, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 2)
		assert.Equal(t, []string{store.ActionPluginDisable, store.ActionPluginEnable}, []string{changes[0].Kind, changes[1].Kind})
	})

	t.Run("a row is written over, and each write keeps its audit row", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		first := time.Date(2026, 12, 14, 15, 48, 0, 0, time.UTC)
		require.NoError(t, set(t, r, "tasks", false, "admin:ada", first))
		second := first.Add(time.Minute)
		require.NoError(t, set(t, r, "tasks", true, "user:bob", second))

		states, err := r.PluginStates(ctx)
		require.NoError(t, err)
		require.Len(t, states, 1, "one row a plugin")
		assertState(t, store.PluginState{ID: "tasks", Enabled: true, ChangedAt: second, ChangedBy: "user:bob"}, states[0])

		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		assert.Equal(t, store.ActionPluginDisable, entries[0].Action)
		assert.Equal(t, store.ActionPluginEnable, entries[1].Action)
	})

	t.Run("a write whose audit row cannot be written stores nothing", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		err := r.SetPluginState(ctx, store.PluginState{ID: "tasks", Enabled: false, ChangedAt: time.Now(), ChangedBy: "admin:ada"},
			store.AuditRow{Actor: "admin:ada", Action: store.ActionPluginDisable, Extra: map[string]any{"broken": make(chan int)}})
		require.Error(t, err)

		states, err := r.PluginStates(ctx)
		require.NoError(t, err)
		assert.Empty(t, states, "the row went back with its audit row")
		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})
}
