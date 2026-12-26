package service

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The delivery with the setting on, over the pinned image: a base's audit log lives in the database of its own, and
// the pass reads every base the token may read — a cursor a log, a backoff a log's own.

// newDeliveryFixtureOn is the delivery's fixture with the setting on: the home's database and the template a base's
// database is made from, and a base in a database of its own for every slug named. The clock, the receiver and the
// writer are the home's fixture's.
func newDeliveryFixtureOn(t *testing.T, slugs ...string) (*deliveryFixture, *strings.Builder, *sql.DB) {
	t.Helper()
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	lines := &strings.Builder{}
	open := teststore.BaseOpener(t, dsn)
	refusing := func(ctx context.Context, database string) (store.Store, error) {
		// A database dropped by hand is refused by the opener, as the open of one that is not there is.
		if stands, err := home.HasDatabase(ctx, database); err == nil && !stands {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	svc := New(home, nil, slog.New(slog.NewTextHandler(lines, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Config{DatabasePerBase: true, OpenDatabase: refusing})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	f := &deliveryFixture{t: t, svc: svc, repo: home, clock: time.Unix(1_800_000_000, 0).UTC()}
	svc.now = func() time.Time { return f.clock }
	f.rec = newReceiver(t, nil)
	svc.webhookClient = f.rec.srv.Client() // the seam: loopback is this test's receiver alone
	f.writer = token(t, svc, store.ScopeRead, store.ScopeWrite)
	for _, slug := range slugs {
		b, err := svc.CreateBundle(t.Context(), "agent", slug, "", "")
		require.NoError(t, err)
		require.NotEmpty(t, b.Database, "the base is made in a database of its own")
		teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	}
	return f, lines, db
}

// cursorOf is the token's cursor on the log of the base named, as the home keeps it — nil where none stands.
func (f *deliveryFixture) cursorOf(slug string) *store.WebhookCursor {
	f.t.Helper()
	for _, c := range f.due().WebhookCursors {
		if c.Database == f.databaseOf(slug) {
			return &c
		}
	}
	return nil
}

// databaseOf is the name of the base's database, as the registry gives it.
func (f *deliveryFixture) databaseOf(slug string) string {
	f.t.Helper()
	b, err := f.svc.bundle(f.t.Context(), slug)
	require.NoError(f.t, err)
	return b.Database
}

// failsFor makes the receiver answer 502 to every post of the bundle named and 204 to the rest.
func (f *deliveryFixture) failsFor(bundle string) {
	f.t.Helper()
	f.rec.setAct(func(w http.ResponseWriter) {
		if strings.Contains(f.rec.at(f.rec.count()-1).body, `"bundle":"`+bundle+`"`) {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// postedAt is the receiver's place of a post, by `bundle/path`.
func (f *deliveryFixture) postedAt(post string) int {
	f.t.Helper()
	return slices.Index(f.postedPaths(), post)
}

// postedPaths is what the receiver was sent, as `bundle/path` in the order it came.
func (f *deliveryFixture) postedPaths() []string {
	f.t.Helper()
	out := make([]string, 0, f.rec.count())
	for i := range f.rec.count() {
		body := f.assertSigned(f.rec.at(i))
		out = append(out, body["bundle"].(string)+"/"+body["path"].(string))
	}
	return out
}

// With the setting on the first pass places a cursor on every log — the home's and each base's — and posts nothing
// from any; then a change in each base reaches the receiver, each signed, in the order of its own feed.
func TestTheWebhookPassReadsEveryBaseUnderTheSetting(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "lab")
	f.withWebhook()

	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1}, st, "the first pass places the cursors and posts nothing")
	require.Zero(t, f.rec.count())
	due := f.due()
	require.Len(t, due.WebhookCursors, 2, "a cursor a base")
	for _, c := range due.WebhookCursors {
		require.NotNil(t, c.Cursor, "placed at the head of that base's feed")
	}

	f.write("ops", "notes/one")
	f.write("lab", "notes/alpha")
	f.write("ops", "notes/two")
	f.clock = f.clock.Add(time.Second)
	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: 3}, st)
	assert.ElementsMatch(t, []string{"ops/notes/one", "lab/notes/alpha", "ops/notes/two"}, f.postedPaths())
	assert.Less(t, f.postedAt("ops/notes/one"), f.postedAt("ops/notes/two"), "in order within a base")

	require.Equal(t, WebhookPassStats{Tokens: 1}, f.pass(), "a pass that finds nothing does nothing")
	require.Equal(t, 3, f.rec.count(), "posted once")
}

// A receiver failing for one base's change puts the backoff on that base's cursor alone: the other base's changes
// are still posted, and the failing one is tried again when its own backoff ends.
func TestAWebhookFailingOnOneBaseHoldsNoOther(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "lab")
	f.withWebhook()
	f.pass()
	f.failsFor("ops")

	f.write("ops", "notes/stubborn")
	f.write("lab", "notes/fine")
	f.clock = f.clock.Add(time.Second)
	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: 1, Failed: 1}, st)
	ops, lab := f.cursorOf("ops"), f.cursorOf("lab")
	require.NotNil(t, ops)
	require.Equal(t, 1, ops.Attempts)
	require.Equal(t, 502, *ops.LastStatus)
	require.NotNil(t, ops.FailingSince)
	require.Equal(t, f.clock.Add(time.Minute), *ops.NextAttemptAt, "the backoff is on that base's cursor")
	require.NotNil(t, lab)
	require.Zero(t, lab.Attempts, "the other base's cursor holds no failure")
	require.Nil(t, lab.NextAttemptAt)

	f.clock = f.clock.Add(30 * time.Second)
	f.write("lab", "notes/again")
	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: 1}, st, "not due on the failing base; the other goes on")
	require.Equal(t, 3, f.rec.count())

	f.clock = f.clock.Add(30 * time.Second)
	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Failed: 1}, st, "the backoff ended: the change is tried again")
	ops = f.cursorOf("ops")
	require.Equal(t, 2, ops.Attempts)
	require.Equal(t, f.clock.Add(5*time.Minute), *ops.NextAttemptAt, "the second failure's backoff, five minutes")
}

// The account's rights are read before the walk, as at every door: a token made for an account walks the bases the
// account holds to-day, not those its row names from the day it was made. A grant revoked between two passes ends
// that base's delivery — its change is not posted and its cursor stands where it was — and a disabled account's
// token is skipped as at a door: nothing is posted for it.
func TestAWebhookWalksTheBasesTheAccountHoldsToDay(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "lab")
	ops, err := f.svc.bundle(t.Context(), "ops")
	require.NoError(t, err)
	lab, err := f.svc.bundle(t.Context(), "lab")
	require.NoError(t, err)
	ada, err := f.repo.CreateUserAs(t.Context(), "ada", "held", store.RoleUser,
		[]store.Grant{{ID: ops.ID, Level: store.LevelRead}, {ID: lab.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	made, err := f.repo.CreateTokenFor(t.Context(), ada.ID, "hooked-ada", hashToken("hooked-ada"), "sk-capsa-",
		[]string{store.ScopeRead}, nil, nil, nil, nil)
	require.NoError(t, err)
	_, err = f.repo.SetTokenWebhook(t.Context(), made.ID, f.rec.srv.URL, fixtureWebhookSecret(), nil)
	require.NoError(t, err)
	f.hooked = made

	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1}, st, "the first pass places a cursor on every base the account holds, and posts nothing")
	due := f.due()
	require.Len(t, due.WebhookCursors, 2, "both bases of the account")
	require.NotNil(t, due.Account, "the token comes with the account it is made for")
	require.Equal(t, "ada", due.UserLogin)
	f.write("ops", "notes/one")
	f.write("lab", "notes/alpha")
	before := f.cursorOf("lab")
	require.NotNil(t, before)

	require.NoError(t, f.repo.SetUserBundles(t.Context(), ada.ID, []store.Grant{{ID: ops.ID, Level: store.LevelRead}}, nil))
	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: 1}, st)
	assert.Equal(t, []string{"ops/notes/one"}, f.postedPaths(), "nothing of the base the account lost")
	after := f.cursorOf("lab")
	require.NotNil(t, after)
	assert.Equal(t, before.Cursor, after.Cursor, "the cursor of the base the account lost stands where it was")
	assert.Zero(t, after.Attempts)

	require.NoError(t, f.repo.SetUserDisabled(t.Context(), ada.ID, true, nil))
	f.write("ops", "notes/two")
	st = f.pass()
	assert.Equal(t, WebhookPassStats{}, st, "a disabled account's token is skipped as at a door: not a token of the pass")
	assert.Equal(t, 1, f.rec.count(), "nothing more was posted")
}

// A base registered while every log of the token stands in a backoff is not left waiting for one to end: the token
// is due, and the pass places the new base's cursor and posts nothing — each log in its backoff is not asked. The
// home's log is put in a backoff by a base's deletion, a change of the home's feed alone.
func TestABaseRegisteredUnderABackoffMakesTheTokenDue(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "gone")
	f.withWebhook()
	f.pass()
	f.failsFor("ops")
	f.write("ops", "notes/stubborn")
	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Failed: 1}, st)
	f.failsFor("gone")
	require.NoError(t, f.svc.DeleteBundle(t.Context(), "agent", "gone"))
	f.clock = f.clock.Add(time.Second)
	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Failed: 1}, st, "the home's log takes the deletion and is not given it")
	posted := f.rec.count()
	require.NotNil(t, f.row().WebhookNextAttemptAt, "the home's log is in a backoff")
	ops := f.cursorOf("ops")
	require.NotNil(t, ops)
	require.NotNil(t, ops.NextAttemptAt, "the base's log is in a backoff")

	newBase, err := f.svc.CreateBundle(t.Context(), "agent", "lab", "", "")
	require.NoError(t, err)
	require.NotEmpty(t, newBase.Database, "registered in a database of its own, after every log stood in a backoff")
	require.Nil(t, f.cursorOf("lab"), "no cursor yet")

	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1}, st, "due by the base that has no cursor; nothing posted: every log stands in its backoff")
	require.Equal(t, posted, f.rec.count())
	lab := f.cursorOf("lab")
	require.NotNil(t, lab, "the new base's cursor is placed")
	require.NotNil(t, lab.Cursor)
}

// A base outside the token's restriction is not walked: nothing of it is posted, and no cursor is made for it.
func TestAWebhookWalksTheBasesTheTokenMayRead(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "lab")
	f.withWebhook("lab")
	f.pass()

	f.write("ops", "notes/hidden")
	f.write("lab", "notes/shown")
	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: 1}, st)
	assert.Equal(t, []string{"lab/notes/shown"}, f.postedPaths())
	due := f.due()
	require.Len(t, due.WebhookCursors, 1, "the base the token may not read has no cursor")
}

// A base whose database is missing is skipped — a line at debug, the pass ends well — and its cursor is left where
// it is: the other bases are posted.
func TestAWebhookPassSkipsABaseWhoseDatabaseIsMissing(t *testing.T) {
	f, lines, db := newDeliveryFixtureOn(t, "ops", "lab")
	f.withWebhook()
	f.pass()
	f.write("ops", "notes/one")
	f.write("lab", "notes/two")
	dropNow(t, db, f.databaseOf("ops"))

	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: 1}, st, "the pass ends well: the base that stands is posted")
	assert.Equal(t, []string{"lab/notes/two"}, f.postedPaths())
	assert.Contains(t, lines.String(), "the webhook's pass goes on without it")
	assert.Contains(t, lines.String(), "base=ops")
	assert.NotContains(t, lines.String(), f.rec.srv.URL)
	assert.NotContains(t, lines.String(), fixtureWebhookSecret())
}

// A webhook cleared under a post ends the token's turn: the change in hand reaches the receiver and is recorded
// nowhere — the write answers ErrNotFound — and no other log's change is posted with the loaded address in that pass.
func TestAWebhookClearedUnderAPostEndsTheTokensTurn(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "lab")
	f.withWebhook()
	f.pass()
	f.write("ops", "notes/first")
	f.write("lab", "notes/second")
	f.rec.setAct(func(w http.ResponseWriter) {
		f.rec.setAct(nil)
		if err := f.repo.ClearTokenWebhook(context.Background(), f.hooked.ID, nil); err != nil {
			t.Error("the clear under the post:", err)
		}
		w.WriteHeader(http.StatusNoContent)
	})

	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1}, st, "posted once, recorded nowhere: the webhook was gone under the post")
	require.Equal(t, 1, f.rec.count(), "one post, then the token's turn ends — whichever log the registry walks first")
	require.Len(t, f.postedPaths(), 1)
	require.Nil(t, f.row().Webhook, "the webhook is cleared")
}

// The pass's bound counts every post attempted — one the receiver does not take as one it does: a base that fails on
// its fiftieth change spends the pass's count as a delivering one does, and the next base's changes wait for the
// next pass.
func TestAWebhookPassCountsEveryPostAttempted(t *testing.T) {
	f, _, _ := newDeliveryFixtureOn(t, "ops", "lab")
	f.withWebhook()
	f.pass()
	for _, slug := range []string{"ops", "lab"} {
		for i := range WebhookPassChanges {
			f.write(slug, "notes/many-"+strconv.Itoa(i))
		}
	}
	failsFor(f, "notes/many-"+strconv.Itoa(WebhookPassChanges-1)) // the fiftieth change of either base is not taken

	st := f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: WebhookPassChanges - 1, Failed: 1}, st)
	require.Equal(t, WebhookPassChanges, f.rec.count(), "no fifty-first post: the base walked second waits for the next pass")
	for len(f.rec.seen) > 0 {
		<-f.rec.seen // the receiver's signal holds one value a post, sixty-four at most: drained before the next pass
	}

	st = f.pass()
	require.Equal(t, WebhookPassStats{Tokens: 1, Posted: WebhookPassChanges - 1, Failed: 1}, st, "the base walked second has its turn; the first is in its backoff")
	require.Equal(t, 2*WebhookPassChanges, f.rec.count())
}

// dropNow drops a database at once — a base's database dropped by hand while the server runs.
func dropNow(t *testing.T, db *sql.DB, name string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
	require.NoError(t, err)
}

// due is the hooked token as the pass lists it, with its cursors.
func (f *deliveryFixture) due() store.Token {
	f.t.Helper()
	due, err := f.repo.WebhookDue(f.t.Context(), f.clock)
	require.NoError(f.t, err)
	for i := range due {
		if due[i].ID == f.hooked.ID {
			return due[i]
		}
	}
	f.t.Fatal("the token is not among the due")
	return store.Token{}
}

// The walk's order: the home's log is never among a token's cursors, the bases follow the registry's order, and a
// log without a cursor is one the first pass places.
func TestWebhookLogsOf(t *testing.T) {
	placed := int64(7)
	next := time.Unix(1_800_000_060, 0)
	rows := []store.BundleDatabase{
		{Database: "", Bundle: store.Bundle{Slug: "home-base"}},
		{Database: "db_b", Bundle: store.Bundle{Slug: "beta"}},
		{Database: "db_a", Bundle: store.Bundle{Slug: "alpha"}},
	}
	tok := &store.Token{WebhookCursors: []store.WebhookCursor{
		{Database: "db_b", Cursor: &placed, Attempts: 2, NextAttemptAt: &next},
	}}
	logs := webhookLogsOf(tok, rows)
	require.Len(t, logs, 2, "the home's log is the token's own columns, never a cursor")
	assert.Equal(t, "db_b", logs[0].base, "the registry's order")
	assert.Equal(t, &placed, logs[0].cursor)
	assert.Equal(t, 2, logs[0].attempts)
	assert.Equal(t, &next, logs[0].next)
	assert.Equal(t, "db_a", logs[1].base)
	assert.Nil(t, logs[1].cursor, "a log not yet placed")
	assert.Zero(t, logs[1].attempts)
}
