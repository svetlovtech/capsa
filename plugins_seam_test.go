package capsa

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/worker"
	"github.com/svetlovtech/capsa/sdk"
)

// fakePasses is a plugin of the tests that gives one pass of every tick, built for the door at every call.
type fakePasses struct{ runs atomic.Int32 }

func (*fakePasses) Rules() []sdk.TypeRule { return nil }

func (f *fakePasses) Passes(worker.Door) []Pass {
	return []Pass{worker.NewPass("fake-pass", nil, time.Second, func(context.Context) error {
		f.runs.Add(1)
		return nil
	})}
}

// The seam of the worker's list: a registered extension's rows join allPasses, each carrying its
// plugin; the list of a tick runs them while the plugin is on and leaves them out while it is off,
// and takes them back when it is on again — as withoutOff decides for the tasks' own rows.
func TestAnExtensionsPassJoinsTheListAndRunsOnlyWhileItsPluginIsOn(t *testing.T) {
	ext := &fakePasses{}
	require.NoError(t, plugin.Register(plugin.Info{ID: "fake", Title: "Fake", Default: true, Section: "/"}, ext))
	t.Cleanup(func() { plugin.Unregister("fake") })

	srv := &Server{}
	all := srv.allPasses(true)
	assert.Contains(t, passNames(all), "fake-pass", "the extension's row is in the list of every pass")
	assert.Contains(t, passNames(all), "release-expired-tasks", "and the tasks' own row stands in it while its extension is attached")
	assert.Equal(t, "fake", passNamed(t, all, "fake-pass").Plugin, "and carries its plugin")

	on := withoutOff(all, func(id string) bool { return id == "fake" })
	off := withoutOff(all, func(string) bool { return false })
	assert.Contains(t, passNames(on), "fake-pass")
	assert.NotContains(t, passNames(off), "fake-pass", "a plugin off leaves its pass out of the tick's list")
	assert.NotContains(t, passNames(off), "release-expired-tasks", "as it does the tasks'")

	// Only the fake's row is Run: the core's need a server of their own.
	runFake := func(list []workerPass) {
		for _, p := range list {
			if p.Plugin == "fake" {
				require.NoError(t, p.Run(t.Context()))
			}
		}
	}
	runFake(off)
	assert.Zero(t, ext.runs.Load(), "not started while the plugin is off")
	runFake(on)
	assert.EqualValues(t, 1, ext.runs.Load(), "started at the tick after the plugin is on")
}
