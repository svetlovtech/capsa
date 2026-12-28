package capsa

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/internal/worker"
	"github.com/svetlovtech/capsa/sdk"
)

// errPanicsOnce is the value a pass of the tests panics with: its text stands for a literal of the store or of a
// request, which no log line may carry.
var errPanicsOnce = errors.New("the panic value's text: a literal of the store, never for a log line")

// panicsOnce is a plugin of the tests whose janitor's row counts the ticks it runs at and panics at the first. The
// row stands in the janitors' block, before every core row: the first tick ends at it and no core row runs there.
type panicsOnce struct {
	ticks int      // the ticks the row ran at; the worker's goroutine alone writes it
	seen  chan int // the count as the row ran: the test's sync point
}

func (*panicsOnce) Rules() []sdk.TypeRule { return nil }

func (p *panicsOnce) Passes(worker.Door) []worker.Pass {
	return []worker.Pass{
		worker.NewJanitor("fake-panics-once", time.Second, func(context.Context) error {
			p.ticks++
			p.seen <- p.ticks
			if p.ticks == 1 {
				panic(errPanicsOnce)
			}
			return nil
		}),
	}
}

// logRecords is a slog handler that keeps every record whole — its level, its message and its attributes — for
// the test to read once the worker has ended.
type logRecords struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *logRecords) Enabled(context.Context, slog.Level) bool { return true }

func (h *logRecords) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // the slog.Handler signature
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *logRecords) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *logRecords) WithGroup(string) slog.Handler      { return h }

// at answers the records of a level, in their order.
func (h *logRecords) at(level slog.Level) []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []slog.Record
	for i := range h.records {
		if h.records[i].Level == level {
			out = append(out, h.records[i])
		}
	}
	return out
}

// A panic in a pass is caught at the tick's boundary: the first tick ends where the pass stood, one record at the
// error level names it — the type of the value and the stack's frames, never the value's text — and the loop goes
// on to the next tick, where the pass runs again. With the test server: the core's rows need one.
func TestAPassThatPanicsEndsItsTickAndTheLoopGoesOn(t *testing.T) {
	ext := &panicsOnce{seen: make(chan int, 16)}
	require.NoError(t, plugin.Register(plugin.Info{ID: "panics-once", Title: "Panics once", Default: true, Section: "/"}, ext))
	t.Cleanup(func() { plugin.Unregister("panics-once") })

	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond}, nil)
	logs := &logRecords{}
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	require.Equal(t, 1, <-ext.seen, "the first tick reached the row, and the row panicked")
	require.Equal(t, 2, <-ext.seen, "the second tick reached it again: the loop went on past the panic")
	cancel()
	<-done
	assert.GreaterOrEqual(t, ext.ticks, 2, "the counter on the fake says at least two: no exact count a slow machine can break")

	atError := logs.at(slog.LevelError)
	require.Len(t, atError, 1, "one record at the error level, and it is the panic's")
	rec := atError[0]
	assert.Equal(t, "capsa: a pass of the worker panicked; the tick ended there and the loop goes on", rec.Message)
	attrs := map[string]any{}
	rec.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.Any(); return true })
	assert.Equal(t, true, attrs["first"], "the start's tick")
	assert.Equal(t, "fake-panics-once", attrs["pass"], "the pass the tick stood on")
	assert.Equal(t, "*errors.errorString", attrs["type"], "the type of the value, and never its text")
	stack, ok := attrs["stack"].(string)
	require.True(t, ok, "the stack is a string")
	assert.Contains(t, stack, "goroutine ", "the stack of the goroutine at the panic")
	assert.Contains(t, stack, "(*server).runPass", "its frames name the walk the pass ran under")

	// The whole record as a handler prints it: the value's text is in no part of it.
	var rendered bytes.Buffer
	require.NoError(t, slog.NewTextHandler(&rendered, nil).Handle(t.Context(), rec))
	assert.NotContains(t, rendered.String(), "a literal of the store", "the value's text never reaches the record")
}

// startPanicsOnce is a plugin of the tests whose START row counts the ticks it ran at and panics at the first.
// The row stands in the start's block, at the first tick alone: the test below is the regression of the start's
// rows lost after a panicked first tick.
type startPanicsOnce struct {
	runs int      // the runs of the row; the worker's goroutine alone writes it
	seen chan int // the count as the row ran: the test's sync point
}

func (*startPanicsOnce) Rules() []sdk.TypeRule { return nil }

func (p *startPanicsOnce) Passes(worker.Door) []worker.Pass {
	return []worker.Pass{
		worker.NewStartPass("fake-start-panics-once", time.Second, func(context.Context) error {
			p.runs++
			p.seen <- p.runs
			if p.runs == 1 {
				panic(errPanicsOnce)
			}
			return nil
		}),
	}
}

// A panic in a pass of the start's block leaves the start's rows pending: the tick answers whether it completed,
// and the loop advances the start only after a completed tick — the second tick runs the start's rows again,
// where before the change they never ran again in the process and a restart alone ran them. The panic is named
// once, and the loop goes on. With the test server: the core's rows need one.
func TestAStartPassThatPanicsRunsAgainAtTheNextTick(t *testing.T) {
	ext := &startPanicsOnce{seen: make(chan int, 16)}
	require.NoError(t, plugin.Register(plugin.Info{ID: "start-panics-once", Title: "Start panics once", Default: true, Section: "/"}, ext))
	t.Cleanup(func() { plugin.Unregister("start-panics-once") })

	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond}, nil)
	logs := &logRecords{}
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	require.Equal(t, 1, <-ext.seen, "the first tick reached the start's row, and the row panicked")
	require.Equal(t, 2, <-ext.seen, "the second tick ran the start's row again: the loop kept the start pending")
	cancel()
	<-done
	assert.GreaterOrEqual(t, ext.runs, 2, "the counter on the fake says at least two")

	atError := logs.at(slog.LevelError)
	require.Len(t, atError, 1, "the panic named once")
	rec := atError[0]
	assert.Equal(t, "capsa: a pass of the worker panicked; the tick ended there and the loop goes on", rec.Message)
	attrs := map[string]any{}
	rec.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.Any(); return true })
	assert.Equal(t, true, attrs["first"], "the start's tick")
	assert.Equal(t, "fake-start-panics-once", attrs["pass"], "the pass the tick stood on")
	assert.NotContains(t, rec.Message, "a literal of the store", "the value's text never reaches the record")
}
