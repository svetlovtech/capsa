// Package worker is the door of the worker's list: the row a plugin brings, the place it asks for, and what
// its row runs with. The root imports the plugins, so a plugin cannot name the root's types: the row stands
// here, a leaf — the standard library and the service alone — and the root keeps its names by alias. Nothing
// here runs a pass: the root builds the list of a tick and walks it in its order.
package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
)

// Interval is how often an hour's pass runs: at the start, then not more than once an hour. The cadence is
// the stamp's; a pass of every tick carries no stamp.
const Interval = time.Hour

// Pass is one row of the worker's list. The root builds the list — the core's rows and the plugins', each at
// its place — and walks it in its order. A plugin builds its rows with NewJanitor, NewStartPass or NewPass and
// never sets Plugin: the root does, from the registry's entry.
type Pass struct {
	// Name says the pass in the log: an identifier, never a value of the work.
	Name string
	// Plugin is the plugin the pass belongs to; "" — the server's own. The list of a tick leaves out a pass
	// whose plugin is off.
	Plugin string
	// Stamp is where an hour's pass notes its last run: one field of the worker's stamps. Nil for a pass of
	// every tick: the stamp is the cadence.
	Stamp *time.Time
	// Bound is how long the pass runs, at most, under a context of its own. A pass that runs out is named once
	// by the walk, which goes on to the next.
	Bound time.Duration
	// Run is the pass under the context the walk gives it. It names its own failures in its own words, and
	// answers Stopped(ctx) at its end: nil for a failure of its own, which it named. The
	// walk reads one thing in it — the bound's end, which it names once.
	Run func(ctx context.Context) error
	// Place is the block of the list the row stands in, said by its constructor and read where the list is
	// built: never by hand.
	Place Place
}

// Place is the block of the list a row stands in. The root reads it where the list is built, once for every
// row, and never sorts: a row's place is its constructor's.
type Place int

const (
	// Tail is the zero value: after the core's rows, in the registry's order. A row of no place stands here.
	Tail Place = iota
	// Head is the janitors' block, before every core row: a pass that hangs holds no janitor.
	Head
	// Start is the start's block — the first tick alone, after the relink and before the notice.
	Start
)

// Due says whether the pass runs at this tick: always for one of every tick; an hour's pass at the start, then
// when Interval has passed since its stamp — sooner while the pass says more stands.
func (p Pass) Due(now time.Time) bool {
	return p.Stamp == nil || p.Stamp.IsZero() || now.Sub(*p.Stamp) >= Interval
}

// NewPass is a row after the core's: the name it says in the log, its stamp (nil: a pass of every tick), its
// bound and its run. The tests are its door: the root's seam tests build a plugin's rows with it. No plugin of
// the tree does — the Tasks plugin's two rows are a janitor's and the start's — so it stands here for those tests
// of another package, which no test file of this package reaches.
func NewPass(name string, stamp *time.Time, bound time.Duration, run func(ctx context.Context) error) Pass {
	return Pass{Name: name, Stamp: stamp, Bound: bound, Run: run}
}

// NewJanitor is a row of the janitors' block, before every core row: a pass of every tick under its bound.
func NewJanitor(name string, bound time.Duration, run func(ctx context.Context) error) Pass {
	return Pass{Name: name, Bound: bound, Run: run, Place: Head}
}

// NewStartPass is a row of the start's block: a pass of the first tick alone, after the relink and before the
// notice.
func NewStartPass(name string, bound time.Duration, run func(ctx context.Context) error) Pass {
	return Pass{Name: name, Bound: bound, Run: run, Place: Start}
}

// Door is what a plugin's row runs with: the needs of a pass at the door that joins it — the service, the
// logger and the root's three helpers behind them, unchanged. The needs are the door's state, per server: a
// plugin cannot take them at its construction — the root attaches before any server exists — only where the
// list is built, when Passes is asked with the door. The root's Server is the one implementation; the core's
// passes call what these wrap and do not move. Nothing here is a transport or a store: the service stands
// between.
type Door interface {
	// Service is the domain: the one way a pass reaches it.
	Service() *service.Service
	// Log is the server's logger.
	Log() *slog.Logger
	// Failed is a pass's failure: one line, unless the pass's context ended — the worker's own end or the
	// bound's, which the walk names.
	Failed(ctx context.Context, warn string, err error)
	// Stopped answers what a pass ends with: its context's error, wrapped, when the context ended it, and nil
	// while the context lives — a failure of the pass's own being its own line.
	Stopped(ctx context.Context) error
	// Silenced says whether a pass's failure is said elsewhere, so the pass says nothing: the worker's own end,
	// which is no failure, or the bound's end, which the walk names once.
	Silenced(ctx context.Context, err error) bool
}

// Passes is what a plugin gives of the worker: its rows, built at every call for the door given — the shape
// Routes(door) took at the routes' table. The root joins them at their places and sets each row's Plugin from
// the registry's entry, so the list of a tick leaves them out while the plugin is off. A nil door builds the
// rows and is touched by the run alone. A plugin without a pass does not implement it.
type Passes interface {
	Passes(door Door) []Pass
}
