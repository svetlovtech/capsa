package mcp

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errDatabaseShut is what the gated fixture's opener answers for a database it refuses: what a dropped
// database's answers.
var errDatabaseShut = errors.New("the database was dropped by hand")

// oneWake is one wake of the reader, run by the test as the signal runs it. It returns once the pass ended:
// what the pass handed the streams is all in them, and what it asked of the gate is all counted. A pass that
// turned on itself on a page that stands where it opened would never end — the wait says so; how long the
// pass took is not asserted.
func (f *fixture) oneWake(t *testing.T) {
	t.Helper()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		f.srv.reader.pass(t.Context())
	}()
	select {
	case <-ended:
	case <-time.After(frameWait):
		t.Fatal("the reader's pass did not end: it turns on a page that stands where it opened")
	}
}

// A base whose database cannot be opened ends the pass that meets it: the page stands where it opened — the log
// keeps its entry and makes has_more true —, the rows read are delivered, and nothing turns on itself while the
// database is away. The next wake asks again; once the database opens, the base's log is read from the entry it
// kept, its beginning. What is asserted is counted between two wakes — what the gate and the reader saw — and
// never by a clock: no wake is wired, the test runs each pass itself, and the reader's own tick stands an hour
// away.
func TestAStreamEndsItsPassWhileABaseDatabaseCannotBeOpened(t *testing.T) {
	var (
		shut atomic.Bool
		away string // the base's database, named once the fixture made it
		// asks counts how many times the shut database was asked to open.
		asks atomic.Int64
	)
	f := newFixtureGated(t, func(database string) bool {
		if database != away || !shut.Load() {
			return false
		}
		asks.Add(1)
		return true
	}, nil)
	own, err := f.repo.GetBundle(t.Context(), ownBundle)
	require.NoError(t, err)
	require.NotEmpty(t, own.Database, "the base is in a database of its own")
	away = own.Database
	// A row of the base's log from before the streams opened: a baseline that cannot read the log's head keeps
	// no entry of it, and a wake once the database opens reads the log from its beginning.
	f.put(t, ownBundle, "notes/before", note)
	require.NoError(t, f.svc.CloseBaseStores()) // nothing stands open: every opening goes through the gate
	shut.Store(true)

	f.srv = New(f.svc, &Options{Version: testVersion})
	f.srv.heartbeat = idleWait // the reader's own tick: no pass in this test that the test did not run
	e := f.endpoint(t, f.plain[tokenReader])
	every := openStream(t, e, `{"name":"memory.changed"}`)
	one := openStream(t, e, `{"name":"memory.changed","arguments":{"bundle":"`+homeBundle+`"}}`)
	_ = every.next(t)
	_ = one.next(t)
	require.Zero(t, f.srv.reader.reads.Load(), "no wake and no tick: the reader has read nothing")

	// A wake: the home's row reaches both streams — the rows read are delivered — and the pass ends there.
	asked := asks.Load()
	f.put(t, homeBundle, "notes/one", note)
	f.oneWake(t)
	assert.Equal(t, "notes/one", every.untilPath(t, "notes/one").Params.Data["path"])
	assert.Equal(t, "notes/one", one.untilPath(t, "notes/one").Params.Data["path"])
	assert.Equal(t, int64(2), asks.Load()-asked, "one wake asks the shut database twice, once a page: the second is opened where the first ended, and stands there")
	assert.Equal(t, int64(3), f.srv.reader.reads.Load(), "two pages for the stream over several logs and one for the stream of the home's bundle: no third")

	// The database is still away: the next wake asks as much again, and no more.
	asked = asks.Load()
	f.put(t, homeBundle, "notes/two", note)
	f.oneWake(t)
	assert.Equal(t, "notes/two", every.untilPath(t, "notes/two").Params.Data["path"])
	assert.Equal(t, "notes/two", one.untilPath(t, "notes/two").Params.Data["path"])
	assert.Equal(t, int64(2), asks.Load()-asked, "the next wake asks as much again")
	assert.Equal(t, int64(6), f.srv.reader.reads.Load(), "and reads as much again: nothing was read between the two wakes")

	// The database opens: the next wake reads the base's log from the entry it kept — its beginning. The row
	// from before the streams opened reaches this stream first, then the row just written.
	shut.Store(false)
	f.put(t, ownBundle, "notes/own", note)
	f.oneWake(t)
	frame := every.untilPath(t, "notes/before")
	assert.Equal(t, ownBundle, frame.Params.Data["bundle"])
	frame = every.untilPath(t, "notes/own")
	assert.Equal(t, ownBundle, frame.Params.Data["bundle"])
}
