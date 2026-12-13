package mcp

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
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
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	svc := service.New(home, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)),
		service.Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	f := &fixture{svc: svc, repo: home, plain: map[string]string{}, wake: feedsignal.New()}
	svc.SetWake(f.wake)
	for name, scopes := range map[string][]string{
		tokenReader: {store.ScopeRead},
		tokenWriter: {store.ScopeRead, store.ScopeWrite},
		tokenAdmin:  {store.ScopeRead, store.ScopeWrite, store.ScopeAdmin},
	} {
		plain, _, err := svc.CreateToken(t.Context(), testCompany, name, scopes, nil)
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

// eventKey tells two occurrences apart: the log and the row's number in it, as a client discards duplicates by it.
func eventKey(eventID string, data map[string]any) string {
	log, _ := data["log"].(string)
	return log + "/" + eventID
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
// base's are one page in the order of their stamps, and its cursor is a position's text. A page followed to its end
// shows every row once — none missed, none repeated — and eventId is the row's number in its own log.
func TestEventsPollSpansEveryLogTheTokenMayRead(t *testing.T) {
	f := newFixtureOn(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	require.Nil(t, base.Error)
	assert.NotRegexp(t, `^[0-9]+$`, base.Result.Cursor, "over several logs the cursor is a position's text")

	// A write in either log; the stamps follow the writes.
	f.put(t, homeBundle, "notes/one", note)
	f.put(t, ownBundle, "notes/four", note)
	f.put(t, homeBundle, "notes/two", note)
	status, _, page := pollCall(t, e, `{"name":"memory.changed","cursor":"`+base.Result.Cursor+`"}`)
	require.Equal(t, http.StatusOK, status)
	require.Nil(t, page.Error)
	require.Len(t, page.Result.Events, 3)
	assert.Equal(t, []string{homeBundle, ownBundle, homeBundle}, []string{
		page.Result.Events[0].Data["bundle"].(string), page.Result.Events[1].Data["bundle"].(string), page.Result.Events[2].Data["bundle"].(string)})
	assert.Equal(t, []string{"notes/one", "notes/four", "notes/two"}, []string{
		page.Result.Events[0].Data["path"].(string), page.Result.Events[1].Data["path"].(string), page.Result.Events[2].Data["path"].(string)})
	// A row names its log: the base's database, and none for the home's.
	_, inHome := page.Result.Events[0].Data["log"]
	assert.False(t, inHome)
	ownLog, _ := page.Result.Events[1].Data["log"].(string)
	assert.NotEmpty(t, ownLog)
	for _, event := range page.Result.Events {
		assert.Equal(t, strconv.Itoa(intOf(event.Data["cursor"])), event.EventID, "eventId is the row's number in its own log")
	}
	assert.Equal(t, false, page.Result.HasMore)
	_, _, again := pollCall(t, e, `{"name":"memory.changed","cursor":"`+page.Result.Cursor+`"}`)
	assert.Empty(t, again.Result.Events, "nothing is left after the page")

	// From the beginning, a page of one row at a time: every row once.
	_, _, whole := pollCall(t, e, `{"name":"memory.changed","cursor":"0"}`)
	require.Nil(t, whole.Error)
	every := make([]string, 0, len(whole.Result.Events))
	for _, event := range whole.Result.Events {
		every = append(every, eventKey(event.EventID, event.Data))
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
			seen[eventKey(event.EventID, event.Data)]++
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
