package capsa

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/worker"
	"github.com/svetlovtech/capsa/sdk"
)

// The tasks' two passes are the plugin's rows behind Passes — main_test.go attaches the plugin: each carries
// its plugin, set by the root from the registry's entry, and a bound of a minute, and the entry's extension
// answers worker.Passes. A unit test: the list is built from a server that started nothing.
func TestTheTasksPassesAreThePluginsRows(t *testing.T) {
	ext, ok := plugin.Extension(plugin.Tasks.ID)
	require.True(t, ok, "the Tasks plugin is attached (main_test.go)")
	_, ok = ext.(worker.Passes)
	assert.True(t, ok, "the extension answers worker.Passes")

	all := (&server{}).allPasses(true)
	janitor, ranks := passNamed(t, all, "release-expired-tasks"), passNamed(t, all, "fill-task-ranks")
	for _, p := range []workerPass{janitor, ranks} {
		assert.Equal(t, plugin.Tasks.ID, p.Plugin, p.Name)
		assert.Equal(t, time.Minute, p.Bound, p.Name)
	}
	assert.Equal(t, worker.Head, janitor.Place, "the janitors' block")
	assert.Equal(t, worker.Start, ranks.Place, "the start's block")
}

// The entry detached — a plugin whose code carries none — the list holds neither of the tasks' names, and the
// others stand in their order. The attach stands again at the cleanup.
func TestTheTasksPassesLeaveTheListWithTheEntry(t *testing.T) {
	ext, ok := plugin.Extension(plugin.Tasks.ID)
	require.True(t, ok, "the Tasks plugin is attached (main_test.go)")
	require.NoError(t, plugin.Attach(plugin.Tasks.ID, nil))
	t.Cleanup(func() { require.NoError(t, plugin.Attach(plugin.Tasks.ID, ext)) })

	s := &server{embed: embedtest.NewFake(store.VectorDim)}
	assert.Equal(t, []string{"expire-sessions", "deliver-webhooks", "sync-connections", "close-idle-base-stores", "fold-query-log",
		"prune-query-log", "fold-journal", "prune-journal", "prune-versions", "purge-trash", "prune-reads-weekly", "sweep-files", "reload-plugins",
		"relink-at-start", "note-no-user", "make-normalised-words", "move-blobs", "index"}, passNames(s.allPasses(true)), "the others stand in their order")
}

// placesPasses is a plugin of the tests that gives a row of every place.
type placesPasses struct{}

func (*placesPasses) Rules() []sdk.TypeRule { return nil }

func (*placesPasses) Passes(worker.Door) []worker.Pass {
	run := func(context.Context) error { return nil }
	return []worker.Pass{
		worker.NewJanitor("fake-head", time.Second, run),
		worker.NewStartPass("fake-start", time.Second, run),
		worker.NewPass("fake-tail", nil, time.Second, run),
	}
}

// A registered extension's rows stand where their constructor said — the shape Routes(door) took at the routes'
// table: the rows are built for the door at every call, and the root sets each row's plugin from the entry. The
// janitors' block comes before every core row, in the registry's order; a start's row between the relink and the
// notice, at the first tick alone; a row of no place after the index.
func TestAnExtensionsRowsStandAtTheirPlaces(t *testing.T) {
	require.NoError(t, plugin.Register(plugin.Info{ID: "places", Title: "Places", Default: true, Section: "/"}, &placesPasses{}))
	t.Cleanup(func() { plugin.Unregister("places") })

	s := &server{embed: embedtest.NewFake(store.VectorDim)}
	all := s.allPasses(true)
	names := passNames(all)
	assert.Equal(t, []string{"release-expired-tasks", "fake-head", "expire-sessions"}, names[:3], "the janitors' block: before every core row")
	relink, notice := slices.Index(names, "relink-at-start"), slices.Index(names, "note-no-user")
	require.NotEqual(t, -1, relink)
	require.NotEqual(t, -1, notice)
	assert.Equal(t, []string{"relink-at-start", "fill-task-ranks", "fake-start", "note-no-user"}, names[relink:notice+1],
		"the start's block, in the registry's order: between the relink and the notice")
	assert.Equal(t, []string{"index", "fake-tail"}, names[len(names)-2:], "a row of no place: after the index")
	for _, name := range []string{"fake-head", "fake-start", "fake-tail"} {
		p := passNamed(t, all, name)
		assert.Equal(t, "places", p.Plugin, "%s: its plugin is the entry's", name)
		assert.Equal(t, time.Second, p.Bound, name)
	}
	assert.NotContains(t, passNames(s.allPasses(false)), "fake-start", "a start's row stands at the first tick alone")
	off := withoutOff(all, func(id string) bool { return id != "places" })
	assert.Equal(t, slices.DeleteFunc(slices.Clone(names), func(n string) bool { return strings.HasPrefix(n, "fake-") }), passNames(off),
		"a plugin off leaves its rows out, and the others stand in their order")
}
