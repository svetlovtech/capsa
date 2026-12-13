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

// settled is how long a reader is left alone before its count of reads is read again: one that turns on itself
// reads many times in it, one whose pass ended reads none.
const settled = 100 * time.Millisecond

// A base whose database cannot be opened ends the pass that meets it: the page stands where it opened — the log
// keeps its entry and makes has_more true —, the rows read are delivered, and the reader returns to the other
// streams; nothing turns on itself while the database is away. The next wake asks again, and once the database
// opens the base's rows reach the stream from the entry it kept.
func TestAStreamEndsItsPassWhileABaseDatabaseCannotBeOpened(t *testing.T) {
	var (
		shut    atomic.Bool
		away    string // the base's database, named once the fixture made it
		streams int64
	)
	shut.Store(true)
	f := newFixtureGated(t, func(database string) bool { return shut.Load() && database == away }, nil)
	own, err := f.repo.GetBundle(t.Context(), ownBundle)
	require.NoError(t, err)
	require.NotEmpty(t, own.Database, "the base is in a database of its own")
	away = own.Database
	require.NoError(t, f.svc.CloseBaseStores()) // nothing stands open: every opening goes through the gate

	e := f.endpoint(t, f.plain[tokenReader])
	every := openStream(t, e, `{"name":"memory.changed"}`)
	one := openStream(t, e, `{"name":"memory.changed","arguments":{"bundle":"`+homeBundle+`"}}`)
	_ = every.next(t)
	_ = one.next(t)
	streams = f.srv.reader.reads.Load()

	// A wake: the home's row reaches both streams, and the pass that met the shut database ends there.
	f.put(t, homeBundle, "notes/after", note)
	assert.Equal(t, "notes/after", every.untilPath(t, "notes/after").Params.Data["path"])
	assert.Equal(t, "notes/after", one.untilPath(t, "notes/after").Params.Data["path"])
	time.Sleep(settled)
	reads := f.srv.reader.reads.Load()
	assert.LessOrEqual(t, reads-streams, int64(4), "the passes end: a page that stands where it opened is not read again")
	time.Sleep(settled)
	assert.Equal(t, reads, f.srv.reader.reads.Load(), "nothing turns on itself while the database is away")

	// The database opens: the next wake reads the base's log from the entry it kept — its beginning.
	shut.Store(false)
	f.put(t, ownBundle, "notes/own", note)
	frame := every.untilPath(t, "notes/own")
	assert.Equal(t, ownBundle, frame.Params.Data["bundle"])
}
