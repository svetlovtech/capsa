package mcp

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// logReads notes each read of the logs of the stores it was put over — the number a read opened after and the
// rows it visited. It is the seam of a stream's reads: one that starts a base at zero visits its whole history.
type logReads struct {
	mu    sync.Mutex
	reads []logRead
}

// logRead is one read of a log.
type logRead struct{ after, rows int64 }

// over wraps a store a database opened: every read of its log is noted.
func (n *logReads) over(st store.Store) store.Store { return &notedStore{Store: st, note: n} }

// taken is what was noted so far; the note starts again.
func (n *logReads) taken() []logRead {
	n.mu.Lock()
	defer n.mu.Unlock()
	reads := n.reads
	n.reads = nil
	return reads
}

func (n *logReads) add(after, rows int64) {
	n.mu.Lock()
	n.reads = append(n.reads, logRead{after: after, rows: rows})
	n.mu.Unlock()
}

// notedStore is a store whose every read of the change log is noted: a wrapper the store on PostgreSQL follows down.
type notedStore struct {
	store.Store
	note *logReads
}

func (s *notedStore) Unwrap() store.Store { return s.Store }

func (s *notedStore) Changes(ctx context.Context, since int64, limit int, bundleIDs []string) ([]store.Change, int64, error) {
	rows, head, err := s.Store.Changes(ctx, since, limit, bundleIDs)
	s.note.add(since, int64(len(rows)))
	return rows, head, err
}

// numeric asserts that a frame is one log's: the id is the row's number alone, the cursor is the base's own
// number, and the row names no log.
func numeric(t *testing.T, frame *streamFrame, what string) {
	t.Helper()
	number := feedCursorText(int64(intOf(frame.Params.Data["cursor"])))
	assert.Equal(t, number, frame.Params.EventID, what+": the id is the number alone")
	assert.Equal(t, number, frame.Params.Cursor, what+": the cursor is the base's own number")
	_, named := frame.Params.Data["log"]
	assert.False(t, named, what+": a row of one log names no log")
}

// A stream that names a base in a database of its own is one log's from its first frame on. Opened by a number,
// it replays by number; its frames, its heartbeats and its event ids carry the base's own numbers; and no read of
// the reader starts that log at zero — each opens at the stream's number, so the rows visited are the rows
// delivered. A position over several logs, sent with the bundle named, is read at the base's entry in it once.
func TestAStreamOfABaseInItsOwnDatabaseKeepsTheBaseNumbers(t *testing.T) {
	seam := &logReads{}
	f := newFixtureGated(t, nil, seam.over)
	f.srv.heartbeat = testHeartbeat
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, ownBundle, "notes/one", note)
	f.put(t, ownBundle, "notes/two", note)
	named := `{"name":"memory.changed","arguments":{"bundle":"` + ownBundle + `"},"cursor":"0"}`

	s := openStream(t, e, named)
	active := s.next(t)
	require.Equal(t, notifyActive, active.Method)
	assert.Equal(t, "0", active.Params.Cursor, "the confirmation carries the cursor the client sent")
	one := s.untilPath(t, "notes/one")
	numeric(t, &one, "a row replayed")
	two := s.untilPath(t, "notes/two")
	numeric(t, &two, "a row replayed")
	at := int64(intOf(two.Params.Data["cursor"])) // the stream's number

	// Three writes, three frames, then a heartbeat.
	var last string
	for _, path := range []string{"notes/three", "notes/four", "notes/five"} {
		f.put(t, ownBundle, path, note)
		frame := s.untilPath(t, path)
		numeric(t, &frame, path)
		last = frame.Params.Cursor
	}
	beat := s.until(t, notifyHeartbeat)
	assert.Regexp(t, `^[0-9]+$`, beat.Params.Cursor, "the heartbeat carries the base's own number")
	assert.Equal(t, last, beat.Params.Cursor, "the position after the last event")

	// The seam: the opening's read opened at 0, the cursor sent; every read of the reader since opened at the
	// stream's number or past it — none starts the base at its beginning again —, and the three rows written
	// are the rows they visited.
	reads := seam.taken()
	require.NotEmpty(t, reads, "the base's log was read")
	assert.Equal(t, int64(0), reads[0].after, "the opening's read: from the cursor sent")
	var visited int64
	for _, read := range reads[1:] {
		assert.GreaterOrEqual(t, read.after, at, "a read of the reader opens at the stream's number")
		visited += read.rows
	}
	assert.Equal(t, int64(3), visited, "the rows the reader visited: the three written, none replayed from zero")

	// A position over several logs — the baseline a poll with no bundle named issues — sent with the bundle
	// named: read at the base's entry in it once, and the stream is by number from its first frame on.
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	assert.NotRegexp(t, `^[0-9]+$`, base.Result.Cursor, "over several logs the baseline is a position's text")
	p := openStream(t, e, `{"name":"memory.changed","arguments":{"bundle":"`+ownBundle+`"},"cursor":"`+base.Result.Cursor+`"}`)
	active = p.next(t)
	require.Equal(t, notifyActive, active.Method)
	assert.False(t, active.Params.Truncated)
	assert.Equal(t, base.Result.Cursor, active.Params.Cursor, "the confirmation carries the cursor the client sent")
	f.put(t, ownBundle, "notes/six", note)
	frame := p.untilPath(t, "notes/six")
	numeric(t, &frame, "a row after a position sent")
	beat = p.until(t, notifyHeartbeat)
	if number, err := strconv.ParseInt(beat.Params.Cursor, 10, 64); assert.NoError(t, err, "the heartbeat carries the base's own number") {
		assert.Equal(t, int64(intOf(frame.Params.Data["cursor"])), number)
	}
	for _, read := range seam.taken() {
		assert.GreaterOrEqual(t, read.after, at, "a read of the reader opens at the base's entry, never at zero")
	}
}
