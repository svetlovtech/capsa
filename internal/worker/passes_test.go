package worker

import (
	"context"
	"go/parser"
	"go/token"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// fakeDoor is the door of the tests: nothing stands behind it. It says the door's shape is six methods a
// struct answers — the root's Server is the one implementation.
type fakeDoor struct{}

func (fakeDoor) Service() *service.Service             { return nil }
func (fakeDoor) Log() *slog.Logger                     { return nil }
func (fakeDoor) Failed(context.Context, string, error) {}
func (fakeDoor) Stopped(ctx context.Context) error     { return ctx.Err() }
func (fakeDoor) Silenced(context.Context, error) bool  { return false }
func (fakeDoor) Passes(Door) []Pass                    { return nil }

var (
	_ Door   = fakeDoor{}
	_ Passes = fakeDoor{}
)

// The package imports the service and the standard library alone, read from its files: a leaf, under the root
// and beside the plugins — the root imports the plugins, and a plugin imports this package.
func TestThePackageIsALeaf(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		require.NoError(t, err, f)
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			std := !strings.Contains(strings.SplitN(path, "/", 2)[0], ".")
			assert.True(t, std || path == "github.com/svetlovtech/capsa/internal/service", "%s imports %s", f, path)
		}
	}
}

// The three constructors say a row's place at its making, and none takes a plugin's id — the root sets it from
// the registry's entry — nor calls the run. A janitor's row and a start's row are of every tick: no stamp.
// NewPass takes the stamp an hour's pass notes its run in, and the zero Place is the tail's.
func TestTheConstructorsSayTheRowsPlace(t *testing.T) {
	calls := 0
	run := func(context.Context) error { calls++; return nil }
	for _, tt := range []struct {
		name, rowName string
		row           Pass
		place         Place
	}{
		{"after the core's rows", "tail", NewPass("tail", nil, time.Minute, run), Tail},
		{"the janitors' block", "head", NewJanitor("head", time.Minute, run), Head},
		{"the start's block", "start", NewStartPass("start", time.Minute, run), Start},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.place, tt.row.Place)
			assert.Equal(t, tt.rowName, tt.row.Name, "the name is the constructor's argument")
			assert.Nil(t, tt.row.Stamp, "a pass of every tick carries no stamp")
			assert.Equal(t, time.Minute, tt.row.Bound, "the bound is the constructor's argument")
			assert.NotNil(t, tt.row.Run)
			assert.Empty(t, tt.row.Plugin, "the root sets the plugin, never a constructor")
			assert.True(t, tt.row.Due(time.Now()), "due at every tick")
		})
	}
	assert.Zero(t, calls, "a constructor calls no run")

	at := time.Now()
	hourly := NewPass("hour's", &at, time.Minute, run)
	assert.Same(t, &at, hourly.Stamp, "an hour's pass notes its run where the caller says")
	assert.False(t, hourly.Due(at), "ran a moment ago")
	assert.True(t, hourly.Due(at.Add(Interval)), "the hour over")
	never := NewPass("never", &time.Time{}, time.Minute, run)
	assert.True(t, never.Due(at), "never ran: a zero stamp is due")
	assert.Zero(t, Tail, "the zero value: a row of no place stands after the core's")
}
