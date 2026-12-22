package mcp

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The fixture over several logs: with the setting on, a base made lives in a database of its own. The bundle of
// ownBundle is in one; the bundle of homeBundle stands in the home, its rows in the home's log.
const (
	ownBundle  = "ops-own"
	homeBundle = "home-base"
	// homeBaseID is the id of the base the fixture stands in the home.
	homeBaseID = "6ec3bd1c-0000-4000-8000-00000000fed4"
)

// standTemplate stands the template on the server of the home's database as capsa serve does: an empty database with
// both extensions, the ledger applied in it, and no store left open on it. The template is dropped when the test ends.
func standTemplate(t *testing.T, db *sql.DB, dsn string) {
	t.Helper()
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE DATABASE "capsa_template" TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	})
	other, err := postgres.InDatabase(dsn, store.TemplateDatabase)
	require.NoError(t, err)
	require.NoError(t, postgres.CreateExtensions(ctx, other))
	template := teststore.StoreOnDSN(t, other)
	require.NoError(t, template.Close())
}

// baseOpener opens a database of the installation as a store, as the configuration's opener does.
func baseOpener(t *testing.T, dsn string) service.OpenDatabase {
	t.Helper()
	return func(_ context.Context, database string) (store.Store, error) {
		other, err := postgres.InDatabase(dsn, database)
		if err != nil {
			return nil, err
		}
		return teststore.StoreOnDSN(t, other), nil
	}
}

// dropDatabases drops the databases when the test ends.
func dropDatabases(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			assert.NoError(t, err)
		})
	}
}

// newFixtureOn is the fixture with the setting on, over two logs: the bundle of ownBundle in a database of its own,
// the bundle of homeBundle in the home. The wake is set as the server sets it — on the service, which gives it to
// every store the registry opens — and the stream's reader is wired to it.
func newFixtureOn(t *testing.T) *fixture {
	t.Helper()
	return newFixtureGated(t, nil, nil)
}

// newFixtureGated is newFixtureOn with databases the opener refuses — refused names each, as a dropped
// database's answers an error; none when it is nil — and wrap over each store it opens, a test's seam; none when
// it is nil. A store the registry opened before stands open: the gate is read by an opening alone.
func newFixtureGated(t *testing.T, refused func(database string) bool, wrap func(store.Store) store.Store) *fixture {
	t.Helper()
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	opener := baseOpener(t, dsn)
	svc := service.New(home, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)),
		service.Config{DatabasePerBase: true, OpenDatabase: func(ctx context.Context, database string) (store.Store, error) {
			if refused != nil && refused(database) {
				return nil, errDatabaseShut
			}
			st, err := opener(ctx, database)
			if err != nil || wrap == nil {
				return st, err
			}
			return wrap(st), nil
		}})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	f := &fixture{svc: svc, repo: home, plain: map[string]string{}, wake: feedsignal.New()}
	svc.SetWake(f.wake)
	for name, scopes := range map[string][]string{
		tokenReader: {store.ScopeRead},
		tokenWriter: {store.ScopeRead, store.ScopeWrite},
		tokenAdmin:  {store.ScopeRead, store.ScopeWrite, store.ScopeAdmin},
	} {
		plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, name, scopes, nil)
		require.NoError(t, err)
		f.plain[name] = plain
	}
	own, err := svc.CreateBundle(t.Context(), "agent", ownBundle, "", "")
	require.NoError(t, err)
	dropDatabases(t, db, store.DatabaseName(own.ID, own.Slug))
	_, err = home.StoreBundle(t.Context(), &store.Bundle{ID: homeBaseID, Slug: homeBundle, Title: "Home base", OKFVersion: "0.3",
		Settings: []byte(`{}`)}, nil)
	require.NoError(t, err)
	f.srv = New(svc, &Options{Version: testVersion, Wake: f.wake})
	return f
}

// idOf is the eventId of a row over several logs, as docs/mcp.md §6a says it: the log's name, a colon and the
// row's number in it. The home's log has no name.
func idOf(data map[string]any) string {
	log, _ := data["log"].(string)
	return log + ":" + strconv.Itoa(intOf(data["cursor"]))
}

// pollCursor reads a number of one log and a position's text over several logs; anything else is refused as not
// issued, as a number's shape that is not one always was.
func TestPollCursorReadsANumberAndAPosition(t *testing.T) {
	var pos service.FeedPosition
	pos.Move("", 12)
	pos.Move("base_ops", 7)
	text, err := pos.Cursor()
	require.NoError(t, err)
	for _, tc := range []struct {
		name, cursor string
		// given says the cursor was sent — a string, empty or not —; null and absent are one, a nil pointer.
		given bool
		// number is the cursor's number when it is a number's, and byNumber says it is one.
		number   int64
		byNumber bool
		position string
		refused  bool
	}{
		{"null or absent", "", false, 0, false, "", false},
		{"zero: the beginning of every log", "0", true, 0, true, "", false},
		{"a number of one log", "12", true, 12, true, "", false},
		{"a position over several logs", text, true, 0, false, text, false},
		{"an empty string", "", true, 0, false, "", true},
		{"a cursor of words", "head", true, 0, false, "", true},
		{"digits and a letter", "12x", true, 0, false, "", true},
		{"a negative cursor", "-1", true, 0, false, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw *string
			if tc.given {
				raw = &tc.cursor
			}
			since, cursor, err := pollCursor(raw)
			if tc.refused {
				var rpc *jsonrpc.Error
				require.ErrorAs(t, err, &rpc)
				assert.Equal(t, int64(jsonrpc.CodeInvalidParams), rpc.Code)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.position, cursor)
			if tc.byNumber {
				require.NotNil(t, since)
				assert.Equal(t, tc.number, *since)
			} else {
				assert.Nil(t, since)
			}
		})
	}
}

// events/poll spans every log the token may read: with a base in a database of its own, the home's rows and the
// base's are one page in the order the feed defines, and its cursor is a position's text. A page followed to its
// end shows every row once — none missed, none repeated — and eventId is the log's name and the row's number in
// it.
func TestEventsPollSpansEveryLogTheTokenMayRead(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	require.Nil(t, base.Error)
	assert.NotRegexp(t, `^[0-9]+$`, base.Result.Cursor, "over several logs the cursor is a position's text")

	// A write in either log. The page is in the order the feed defines — the stamps across the logs, a log's rows by
	// their numbers — and two writes can land in one millisecond: a tie stands by the log's name, the home's first.
	f.put(t, homeBundle, "notes/one", note)
	f.put(t, ownBundle, "notes/four", note)
	f.put(t, homeBundle, "notes/two", note)
	status, _, page := pollCall(t, e, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	require.Equal(t, http.StatusOK, status)
	require.Nil(t, page.Error)
	require.Len(t, page.Result.Events, 3)
	events := page.Result.Events
	paths := []string{events[0].Data["path"].(string), events[1].Data["path"].(string), events[2].Data["path"].(string)}
	// The home's first row is first: written before the others, and on a tie the home's name stands first. The
	// base's row follows it, or stands past the home's second — only when the two share a stamp.
	assert.Equal(t, "notes/one", paths[0])
	if paths[1] == "notes/two" {
		assert.Equal(t, "notes/four", paths[2])
		assert.Equal(t, events[1].Data["at"], events[2].Data["at"], "the base's row stands past the home's second only on a tie")
	} else {
		assert.Equal(t, []string{"notes/four", "notes/two"}, paths[1:])
	}
	// A row names its log: the base's database, and none for the home's.
	_, inHome := events[0].Data["log"]
	assert.False(t, inHome)
	for _, event := range events {
		path := event.Data["path"].(string)
		assert.Equal(t, map[string]string{"notes/one": homeBundle, "notes/four": ownBundle, "notes/two": homeBundle}[path], event.Data["bundle"])
		if path == "notes/four" {
			ownLog, _ := event.Data["log"].(string)
			assert.NotEmpty(t, ownLog)
		}
		assert.Equal(t, idOf(event.Data), event.EventID, "eventId is the log's name and the row's number in it")
	}
	assert.Equal(t, false, page.Result.HasMore)
	_, _, again := pollCall(t, e, `{"name":"memory.changed","cursor":"`+page.Result.Cursor+`"}`)
	assert.Empty(t, again.Result.Events, "nothing is left after the page")

	// From the beginning, a page of one row at a time: every row once.
	_, _, whole := pollCall(t, e, `{"name":"memory.changed","cursor":"0"}`)
	require.Nil(t, whole.Error)
	every := make([]string, 0, len(whole.Result.Events))
	// The id alone tells two occurrences apart: a client discards duplicates by it.
	for _, event := range whole.Result.Events {
		every = append(every, event.EventID)
	}
	assert.NotEmpty(t, every)
	seen := map[string]int{}
	cursor, pages := "0", 0
	for {
		_, raw, part := pollCall(t, e, `{"name":"memory.changed","cursor":"`+cursor+`","maxEvents":1}`)
		require.Nil(t, part.Error, raw)
		if len(part.Result.Events) == 0 {
			break
		}
		pages++
		require.Less(t, pages, 500, "a page that never ends")
		for _, event := range part.Result.Events {
			seen[event.EventID]++
		}
		assert.NotRegexp(t, `^[0-9]+$`, part.Result.Cursor, "the page ends at a position, never at a number of no one log")
		cursor = part.Result.Cursor
		if !part.Result.HasMore {
			break
		}
	}
	once := make([]string, 0, len(seen))
	for key, count := range seen {
		assert.Equal(t, 1, count, "a row shown twice: "+key)
		once = append(once, key)
	}
	assert.ElementsMatch(t, every, once, "none missed, none repeated")
}

// untilPath waits for the event frame of a concept's path, past the other rows that reach the stream.
func (c *streamClient) untilPath(t *testing.T, path string) streamFrame {
	t.Helper()
	for {
		f := c.next(t)
		switch f.Method {
		case notifyEvent:
			if f.Params.Data["path"] == path {
				return f
			}
		case notifyHeartbeat:
		default:
			t.Fatalf("expected an event, got %s", f.Method)
		}
	}
}

// inOrder says whether part is a subsequence of whole: each of its keys in whole, after the one before.
func keysInOrder(part, whole []string) bool {
	next := 0
	for _, key := range part {
		for next < len(whole) && whole[next] != key {
			next++
		}
		if next == len(whole) {
			return false
		}
		next++
	}
	return true
}

// keysGone says whether part holds no key of gone: a page opened at a frame's cursor repeats no row before that
// frame. keysInOrder alone lets them stand before the rest.
func keysGone(part, gone []string) bool {
	for _, key := range gone {
		if slices.Contains(part, key) {
			return false
		}
	}
	return true
}

// pageKeys are the ids of a page's events, in its order.
func pageKeys(page *eventsAnswer) []string {
	keys := make([]string, 0, len(page.Result.Events))
	for _, event := range page.Result.Events {
		keys = append(keys, event.EventID)
	}
	return keys
}

// frameKey is the id of an event frame.
func frameKey(frame *streamFrame) string { return frame.Params.EventID }

// A write in a base's own database wakes a stream of the home's process at once: the signal is set on every
// store the registry opens, and the frame comes with no heartbeat to wait for — none is due for a minute.
func TestAWriteInABaseDatabaseWakesAStreamOfTheHome(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	s := openStream(t, e, `{"name":"memory.changed","heartbeatMs":60000}`)
	active := s.next(t)
	require.Equal(t, notifyActive, active.Method)
	assert.NotRegexp(t, `^[0-9]+$`, active.Params.Cursor, "over several logs the baseline is a position's text")

	f.put(t, ownBundle, "notes/own", note)
	frame := s.untilPath(t, "notes/own")
	assert.Equal(t, ownBundle, frame.Params.Data["bundle"])
	assert.Equal(t, "notes/own", frame.Params.Data["path"])
	ownLog, _ := frame.Params.Data["log"].(string)
	assert.NotEmpty(t, ownLog, "the row names its log: the base's database")
	assert.Equal(t, idOf(frame.Params.Data), frame.Params.EventID)
	assert.NotRegexp(t, `^[0-9]+$`, frame.Params.Cursor, "the frame's cursor is the position after the row")
	// That position is a page's: what follows it is nothing, and the next write of the home is one frame.
	_, _, after := pollCall(t, e, `{"name":"memory.changed","cursor":"`+frame.Params.Cursor+`"}`)
	assert.Empty(t, after.Result.Events)
	f.put(t, homeBundle, "notes/home", note)
	frame = s.untilPath(t, "notes/home")
	_, inHome := frame.Params.Data["log"]
	assert.False(t, inHome, "a row of the home names no log")
}

// A stream that returns with the position a page over two logs answered replays from it: every row of both
// logs once, in the page's order, none missed and none repeated; each frame carries the position after every
// row replayed up to it, which opens the rest of the page and no row before it again; and what is written from
// now on reaches it.
func TestAStreamReplaysFromAPositionAcrossTwoLogs(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	f.put(t, homeBundle, "notes/one", note)
	f.put(t, ownBundle, "notes/four", note)
	f.put(t, homeBundle, "notes/two", note)
	f.put(t, ownBundle, "notes/five", note)
	_, _, page := pollCall(t, e, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	require.Len(t, page.Result.Events, 4)
	// Nothing listens to a wake while the stream opens: it is the backlog the cursor names.
	restarted := New(f.svc, &Options{Version: testVersion, Wake: f.wake})
	streamed := &endpoint{t: t, url: served(t, restarted) + "/mcp", token: f.plain[tokenReader]}
	s := openStream(t, streamed, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	active := s.next(t)
	assert.Equal(t, notifyActive, active.Method)
	assert.False(t, active.Params.Truncated)
	assert.Equal(t, base.Result.Cursor, active.Params.Cursor, "the confirmation carries the cursor the client sent")
	frames := make([]streamFrame, 0, len(page.Result.Events))
	for range page.Result.Events {
		frames = append(frames, s.until(t, notifyEvent))
	}
	got := make([]string, 0, len(frames))
	for i := range frames {
		got = append(got, frameKey(&frames[i]))
	}
	assert.Equal(t, pageKeys(&page), got, "none missed, none repeated, in the page's order")
	seen := map[string]int{}
	for _, key := range got {
		seen[key]++
		assert.Equal(t, 1, seen[key], "a row shown twice: "+key)
	}
	rest := pageKeys(&page)
	for i, frame := range frames {
		// What the pass of the near edges writes after a concept stands follows the page's rows.
		_, _, after := pollCall(t, e, `{"name":"memory.changed","cursor":"`+frame.Params.Cursor+`"}`)
		// A row the pass writes later stands in that page too, and a row of a lesser number written late is
		// nobody's: the page's remaining rows are there, in their order — and no row before this frame again.
		shown := pageKeys(&after)
		assert.True(t, keysGone(shown, rest[:i+1]), "the position after a frame holds no row before it: %v", shown)
		assert.True(t, keysInOrder(rest[i+1:], shown), "the position after a row opens the rest of the page")
	}
	f.put(t, homeBundle, "notes/after", note)
	assert.Equal(t, "notes/after", s.untilPath(t, "notes/after").Params.Data["path"])
}

// Over several logs eventId is the log's name and the row's number in it: ":5" for a row of the home's, whose log
// has no name, and "b_ops_…:5" for a base's. One number stands in several logs — the first write of each log
// here takes the same — and two rows under one number are two events: two ids, and a client that keeps one of
// each id keeps both. The id is the same from a poll and from a stream, and from a page asked again.
func TestEventIdIsTheLogAndTheNumberAcrossLogs(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	f.put(t, homeBundle, "notes/one", note)
	f.put(t, ownBundle, "notes/four", note)
	f.put(t, homeBundle, "notes/two", note)
	params := `{"name":"memory.changed","cursor":"` + base.Result.Cursor + `"}`
	_, _, first := pollCall(t, e, params)
	require.Nil(t, first.Error)
	at := map[string]int{}
	for i := range first.Result.Events {
		at[first.Result.Events[i].Data["path"].(string)] = i
	}
	require.Contains(t, at, "notes/one")
	require.Contains(t, at, "notes/four")
	home, own := first.Result.Events[at["notes/one"]], first.Result.Events[at["notes/four"]]
	require.Equal(t, home.Data["cursor"], own.Data["cursor"], "one number in two logs")
	_, inHome := home.Data["log"]
	assert.False(t, inHome, "a row of the home names no log")
	assert.Equal(t, ":"+strconv.Itoa(intOf(home.Data["cursor"])), home.EventID, "the home's row: its number alone")
	ownLog, _ := own.Data["log"].(string)
	require.NotEmpty(t, ownLog, "a base's row names its log: the database")
	assert.Equal(t, ownLog+":"+strconv.Itoa(intOf(own.Data["cursor"])), own.EventID, "a base's row: the log, the number")
	// A client that discards duplicates by the id alone keeps both — and every other row.
	kept := map[string]struct{}{}
	for _, event := range first.Result.Events {
		assert.Equal(t, idOf(event.Data), event.EventID)
		kept[event.EventID] = struct{}{}
	}
	assert.Len(t, kept, len(first.Result.Events), "a dedup by the id alone keeps every row")

	_, _, again := pollCall(t, e, params)
	s := openStream(t, e, params)
	_ = s.next(t)
	for i := range first.Result.Events {
		event := first.Result.Events[i]
		assert.Equal(t, event.EventID, again.Result.Events[i].EventID, "a page asked again")
		frame := s.until(t, notifyEvent)
		assert.Equal(t, event.EventID, frame.Params.EventID, "the stream's frame of the row")
		assert.Equal(t, event.Data["log"], frame.Params.Data["log"])
	}
}

// A base named is one log's, in a database of its own too: the id of its row is the number alone, as over one log
// and as it always was, from a poll and from a stream.
func TestABaseNamedKeepsTheBareEventId(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, ownBundle, "notes/four", note)
	_, _, page := pollCall(t, e, `{"name":"memory.changed","arguments":{"bundle":"`+ownBundle+`"},"cursor":"0"}`)
	require.Nil(t, page.Error)
	require.NotEmpty(t, page.Result.Events)
	for _, event := range page.Result.Events {
		assert.Regexp(t, `^[0-9]+$`, event.EventID, "one log: the id is the number alone")
		_, named := event.Data["log"]
		assert.False(t, named, "a page of one log names no log")
	}
	s := openStream(t, e, `{"name":"memory.changed","arguments":{"bundle":"`+ownBundle+`"},"cursor":"0"}`)
	_ = s.next(t)
	assert.Regexp(t, `^[0-9]+$`, s.untilPath(t, "notes/four").Params.EventID, "the stream of one log too")
}

// A stream that returns past a page starts at the baseline at every head and is told so: nothing of the backlog
// is replayed, over two logs as over one, and what is written from now on reaches it.
func TestAStreamPastAPageIsTruncatedAcrossTwoLogs(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	for i := range 12 {
		f.put(t, homeBundle, "notes/home/"+strconv.Itoa(i), note)
		f.put(t, ownBundle, "notes/own/"+strconv.Itoa(i), note)
	}
	_, _, page := pollCall(t, e, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	require.Len(t, page.Result.Events, 24)
	// The page under a budget that cannot hold it: more follows.
	f.srv.opts.MaxResultBytes = jsonBytes(page.Result.Events[0]) * 20
	_, _, cut := pollCall(t, e, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	require.True(t, cut.Result.HasMore, "the page is cut by the budget")

	s := openStream(t, e, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	active := s.next(t)
	assert.Equal(t, notifyActive, active.Method)
	assert.True(t, active.Params.Truncated)
	assert.NotRegexp(t, `^[0-9]+$`, active.Params.Cursor)
	_, _, afterHead := pollCall(t, e, `{"name":"memory.changed","cursor":"`+active.Params.Cursor+`"}`)
	assert.Empty(t, afterHead.Result.Events, "the confirmation's cursor is the baseline at every head")
	f.put(t, ownBundle, "notes/after", note)
	assert.Equal(t, "notes/after", s.untilPath(t, "notes/after").Params.Data["path"])
}

// The refusals are the extension's, and events/poll and events/stream answer the same: a cursor that does not
// decode is not one this server issued. The extension takes no since: a request that carries one beside a
// cursor is opened by the cursor alone.
func TestEventsRefuseACursorThatDoesNotDecodeAcrossLogs(t *testing.T) {
	f := newFixtureOn(t)
	_, _, base := pollCall(t, f.endpoint(t, f.plain[tokenReader]), `{"name":"memory.changed","cursor":null}`)
	f.put(t, ownBundle, "notes/own", note)
	garbage := base64.RawURLEncoding.EncodeToString([]byte("not a position"))
	type answer struct {
		Error *errorDetail `json:"error"`
	}
	e := f.endpoint(t, f.plain[tokenReader])
	status, raw := e.post(methodStream, revisionBody(t, streamID, methodStream, `{"name":"memory.changed","cursor":"`+garbage+`"}`), nil)
	var refused answer
	require.NoError(t, json.Unmarshal([]byte(raw), &refused))
	require.NotNil(t, refused.Error, "refused: %s", raw)
	pollStatus, pollRaw := e.request(methodPoll, `{"name":"memory.changed","cursor":"`+garbage+`"}`)
	var poll answer
	require.NoError(t, json.Unmarshal([]byte(pollRaw), &poll))
	assert.Equal(t, poll.Error, refused.Error, "the same error as events/poll")
	assert.Equal(t, pollStatus, status, "and the same HTTP status")
	require.Zero(t, f.srv.reader.count(), "no stream opened")

	both := `{"name":"memory.changed","since":0,"cursor":"` + base.Result.Cursor + `"}`
	s := openStream(t, e, both)
	active := s.next(t)
	assert.Equal(t, notifyActive, active.Method)
	assert.False(t, active.Params.Truncated)
	assert.Equal(t, "notes/own", s.untilPath(t, "notes/own").Params.Data["path"])
}

// Over several logs a number other than 0 names no log: a cursor this server did not issue, and both doors answer
// it as one that does not decode — InvalidParams, the same error and the same HTTP status — and no stream opens.
func TestABareNumberIsRefusedAcrossLogsAsNotIssued(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	type answer struct {
		Error *errorDetail `json:"error"`
	}
	status, raw := e.request(methodPoll, `{"name":"memory.changed","cursor":"5"}`)
	var poll answer
	require.NoError(t, json.Unmarshal([]byte(raw), &poll))
	require.NotNil(t, poll.Error, "refused: %s", raw)
	assert.Equal(t, int64(jsonrpc.CodeInvalidParams), poll.Error.Code)
	assert.Equal(t, http.StatusBadRequest, status, "the transport's status of InvalidParams")
	streamStatus, streamRaw := e.post(methodStream, revisionBody(t, streamID, methodStream, `{"name":"memory.changed","cursor":"5"}`), nil)
	var stream answer
	require.NoError(t, json.Unmarshal([]byte(streamRaw), &stream))
	assert.Equal(t, poll.Error, stream.Error, "the same error as events/poll")
	assert.Equal(t, status, streamStatus, "and the same HTTP status")
	assert.Zero(t, f.srv.reader.count(), "no stream opened")
}

// A stream opened from 0 — the beginning of every log — with no bundle named opens over two logs: the first
// page's position is read as a position, never as a number, its rows come in the page's order, none missed and
// none repeated, each frame carries the position after every row replayed up to it — which opens the rest of the
// page and no row before it again — and what is written from now on reaches it.
func TestAStreamOpensFromZeroAcrossTwoLogs(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, homeBundle, "notes/one", note)
	f.put(t, ownBundle, "notes/four", note)
	_, _, whole := pollCall(t, e, `{"name":"memory.changed","cursor":"0"}`)
	require.Nil(t, whole.Error)
	assert.NotRegexp(t, `^[0-9]+$`, whole.Result.Cursor, "over several logs the page from 0 ends at a position")

	s := openStream(t, e, `{"name":"memory.changed","cursor":"0"}`)
	active := s.next(t)
	require.Equal(t, notifyActive, active.Method)
	assert.False(t, active.Params.Truncated)
	assert.Equal(t, "0", active.Params.Cursor, "the confirmation carries the cursor the client sent")
	frames := make([]streamFrame, 0, len(whole.Result.Events))
	for range whole.Result.Events {
		frames = append(frames, s.until(t, notifyEvent))
	}
	got := make([]string, 0, len(frames))
	keys := pageKeys(&whole)
	for i := range frames {
		assert.NotRegexp(t, `^[0-9]+$`, frames[i].Params.Cursor, "each frame carries the position after its row, never a number of one log")
		got = append(got, frameKey(&frames[i]))
		// A row the pass of the near edges writes later stands in that page too: the page's remaining rows are
		// there, in their order — and no row before this frame again.
		_, _, after := pollCall(t, e, `{"name":"memory.changed","cursor":"`+frames[i].Params.Cursor+`"}`)
		require.Nil(t, after.Error, "the frame's cursor is one the poll takes")
		shown := pageKeys(&after)
		assert.True(t, keysGone(shown, keys[:i+1]), "the position after a frame holds no row before it: %v", shown)
		assert.True(t, keysInOrder(keys[i+1:], shown), "the position after a row opens the rest of the page")
	}
	assert.Equal(t, pageKeys(&whole), got, "every row of both logs from the beginning, in the page's order")
	f.put(t, ownBundle, "notes/after", note)
	assert.Equal(t, "notes/after", s.untilPath(t, "notes/after").Params.Data["path"])
}

// A page of a named bundle cut by the byte budget resumes after the rows it kept, from a position's cursor too: the
// cursor a poll over several logs issued, sent with the bundle named, opens the base's own log, and the cut page's
// cursor is that position with the base's entry moved to its last row kept — the others as they were — so the next
// poll shows the rest once, and never the same prefix again.
func TestANamedBundlePageCutByTheBudgetResumesAfterItsRows(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	for i := range 6 {
		f.put(t, ownBundle, "notes/own/"+strconv.Itoa(i), note)
	}
	pathsOf := func(page *eventsAnswer) []string {
		paths := make([]string, 0, len(page.Result.Events))
		for _, event := range page.Result.Events {
			paths = append(paths, event.Data["path"].(string))
		}
		return paths
	}
	params := `{"name":"memory.changed","arguments":{"bundle":"` + ownBundle + `"},"cursor":"` + base.Result.Cursor + `"}`
	_, _, whole := pollCall(t, e, params)
	require.Nil(t, whole.Error)
	every := pathsOf(&whole)
	require.Len(t, every, 6)

	// The same page under a budget that cannot hold it.
	f.srv.opts.MaxResultBytes = jsonBytes(whole.Result.Events[0]) * 3
	_, _, cut := pollCall(t, e, params)
	require.Nil(t, cut.Error, "the page answers")
	require.True(t, cut.Result.HasMore, "the page is cut by the budget")
	kept := len(cut.Result.Events)
	require.Positive(t, kept)
	require.Less(t, kept, len(every), "the budget held a part of the page")
	assert.Equal(t, every[:kept], pathsOf(&cut))
	assert.NotRegexp(t, `^[0-9]+$`, cut.Result.Cursor, "a position: the base's entry moved, the others as they were")
	opened, err := service.ReadFeedPosition(base.Result.Cursor)
	require.NoError(t, err)
	moved, err := service.ReadFeedPosition(cut.Result.Cursor)
	require.NoError(t, err)
	own, err := f.repo.GetBundle(t.Context(), ownBundle)
	require.NoError(t, err)
	assert.Equal(t, intOf(whole.Result.Events[kept-1].Data["cursor"]), int(moved.ReadAfter(own.Database)), "the base's entry: its last row kept")
	assert.Equal(t, opened.ReadAfter(""), moved.ReadAfter(""), "the home's entry as the position had it")

	f.srv.opts.MaxResultBytes = 1 << 20
	_, _, rest := pollCall(t, e, `{"name":"memory.changed","arguments":{"bundle":"`+ownBundle+`"},"cursor":"`+cut.Result.Cursor+`"}`)
	require.Nil(t, rest.Error)
	assert.Equal(t, every[kept:], pathsOf(&rest), "the rest follows once")
	assert.False(t, rest.Result.HasMore)
}
