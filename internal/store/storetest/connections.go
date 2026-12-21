package storetest

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// connectionSecret is the JSON text a connection's secret is stored as — shaped as a provider's refresh token,
// a fixture and nothing else.
const connectionSecret = `{"refresh_token":"fixture-refresh-token"}`

// aConnection is a well-formed connection of a bundle: Google Drive, a root, due at the instant named.
func aConnection(bundleID string, due time.Time) *store.Connection {
	return &store.Connection{BundleID: bundleID, Provider: "gdrive", Title: "Papers", Root: "folder-1",
		MimeTypes: []string{"application/pdf"}, MaxMB: 20, NextPassAt: due, State: store.ConnectionActive}
}

// connectionAudit is the audit row of a connection's write, as the service builds one: the action, the actor and
// the connection's id among the detail.
func connectionAudit(action, actor string, extra map[string]any) store.AuditRow {
	return store.AuditRow{Actor: actor, Action: action, Extra: extra}
}

// Connections is the suite of the connections through the store: made with its secret in one request and its row
// last, read back without the secret, changed whole, dropped with the assets standing; the due a page of the
// active alone; the cursor moved under the cursor the pass read; a refused page and a run-out token; an asset
// found by the provider's id of it. A test seeds through the interface alone and asserts through its answers.
func Connections(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a connection is made with its secret, its row last, and read back without it", func(t *testing.T) {
		aConnectionIsMadeWithItsSecretAndReadBackWithoutIt(t, newStore)
	})
	t.Run("a change sets the settings whole, makes an idle one due, and rewrites the secret where one is given", func(t *testing.T) {
		aChangeSetsAConnectionsSettingsWhole(t, newStore)
	})
	t.Run("a drop leaves the assets and their bytes, and takes the secret", func(t *testing.T) {
		aDropLeavesTheAssetsAndTakesTheSecret(t, newStore)
	})
	t.Run("the due are a page of the active alone, by their next pass", func(t *testing.T) {
		theDueAreAPageOfTheActiveAlone(t, newStore)
	})
	t.Run("a wake makes the active ones among its ids due at once, and nothing else moves", func(t *testing.T) {
		aWakeMakesTheActiveOnesDueAtOnce(t, newStore)
	})
	t.Run("the cursor moves under the cursor the pass read, its row last where changes stood", func(t *testing.T) {
		theCursorMovesUnderTheCursorThePassRead(t, newStore)
	})
	t.Run("a refused page grows the failures and moves the next pass; a token run out is refused", func(t *testing.T) {
		aRefusedPageGrowsTheFailures(t, newStore)
	})
	t.Run("an ill-formed connection, a taken title and an unknown id are refused by name", func(t *testing.T) {
		anIllFormedConnectionIsRefusedByName(t, newStore)
	})
	t.Run("an asset is found by the connection and the provider's id of it", func(t *testing.T) {
		anAssetIsFoundByTheProvidersId(t, newStore)
	})
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aConnectionIsMadeWithItsSecretAndReadBackWithoutIt(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	due := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

	made, err := r.CreateConnection(ctx, aConnection(b.ID, due), connectionSecret,
		connectionAudit(store.ActionConnectionCreate, "admin:ada", map[string]any{"provider": "gdrive"}))
	require.NoError(t, err)
	assert.Positive(t, made.ID)
	assert.Equal(t, b.ID, made.BundleID)
	assert.Equal(t, []string{"application/pdf"}, made.MimeTypes)
	assert.Equal(t, "", made.Cursor, "no pass ran: the cursor is empty")
	assert.Nil(t, made.CursorAt, "and its instant is NULL")
	assert.Zero(t, made.Backoff)
	assert.Equal(t, store.ConnectionActive, made.State)
	assert.True(t, made.NextPassAt.Equal(due), "the next pass is the one named")

	got, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, *made, *got)

	list, err := r.ListConnections(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, *made, list[0])
	other := seedBundle(t, r, "other")
	list, err = r.ListConnections(ctx, other.ID)
	require.NoError(t, err)
	assert.Empty(t, list, "a bundle's connections alone")

	secret, err := r.ConnectionSecret(ctx, made.ID)
	require.NoError(t, err)
	assert.JSONEq(t, connectionSecret, secret, "the secret is read by the one method that calls the provider")

	raw, err := json.Marshal(made)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "fixture-refresh-token", "the secret is in no view")
	assert.NotContains(t, string(raw), "cursor\"", "the cursor's value is in no view")

	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1, "the bundle's seeding writes no row; the connection's write one")
	assert.Equal(t, store.ActionConnectionCreate, entries[0].Action)
	assert.Equal(t, "admin:ada", entries[0].Actor)
	ref := strconv.FormatInt(made.ID, 10)
	assert.Equal(t, ref, entries[0].Path, "the connection's id, where a concept's row names its path")
	assert.NotContains(t, entries[0].Path+string(entries[0].Detail), "Papers", "never the title: identifiers alone")
	assert.JSONEq(t, `{"provider":"gdrive"}`, string(entries[0].Detail))
	assert.NotContains(t, string(entries[0].Detail), "fixture-refresh-token", "never the secret")

	// The write is a change of the feed, read as the feed answers it and not only as the log keeps it.
	page, _, err := r.Changes(ctx, 0, 10, nil)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, store.ActionConnectionCreate, page[0].Kind)
	assert.Equal(t, "kb", page[0].Bundle)
	assert.Equal(t, ref, page[0].Path, "the id again, and no title")
	assert.Zero(t, page[0].Version, "no concept was written")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aChangeSetsAConnectionsSettingsWhole(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)),
		connectionSecret, connectionAudit(store.ActionConnectionCreate, "admin:ada", nil))
	require.NoError(t, err)

	// A pass moved the cursor and a page was refused: one failure stands, and the cursor where it is.
	_, err = r.ConnectionSynced(ctx, made.ID, "", "page-7", time.Now().Add(time.Hour), nil)
	require.NoError(t, err)
	require.NoError(t, r.ConnectionFailed(ctx, made.ID, 2*time.Minute))
	changed := *made
	changed.Title, changed.Root, changed.MimeTypes, changed.MaxMB, changed.State = "Articles", "folder-2", nil, 5, store.ConnectionPaused
	got, err := r.UpdateConnection(ctx, made.ID, &changed, "", connectionAudit(store.ActionConnectionUpdate, "admin:ada", nil))
	require.NoError(t, err)
	assert.Equal(t, "Articles", got.Title)
	assert.Equal(t, "folder-2", got.Root)
	assert.Empty(t, got.MimeTypes, "no type named: every type a reader takes")
	assert.Equal(t, 5, got.MaxMB)
	assert.Equal(t, store.ConnectionPaused, got.State)
	assert.Equal(t, "page-7", got.Cursor, "the cursor is the pass's alone to move")
	assert.Equal(t, 1, got.Backoff, "and the failures too")

	secret, err := r.ConnectionSecret(ctx, made.ID)
	require.NoError(t, err)
	assert.JSONEq(t, connectionSecret, secret, "an empty text leaves the secret")

	// Made active again by a hand: due now, its failures forgotten — whatever the next pass was.
	changed.State = store.ConnectionActive
	got, err = r.UpdateConnection(ctx, made.ID, &changed, `{"refresh_token":"fixture-another"}`,
		connectionAudit(store.ActionConnectionUpdate, "admin:ada", nil))
	require.NoError(t, err)
	assert.Equal(t, store.ConnectionActive, got.State)
	assert.Zero(t, got.Backoff)
	assert.WithinDuration(t, time.Now(), got.NextPassAt, time.Minute, "due at once")
	secret, err = r.ConnectionSecret(ctx, made.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"refresh_token":"fixture-another"}`, secret, "a secret given is the secret kept")

	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 3, "two changes of the doors and no row of the pass: nothing changed")
	assert.Equal(t, store.ActionConnectionUpdate, entries[2].Action)
	assert.Equal(t, strconv.FormatInt(made.ID, 10), entries[2].Path, "the id, never the new title")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aDropLeavesTheAssetsAndTakesTheSecret(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret,
		connectionAudit(store.ActionConnectionCreate, "admin:ada", nil))
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/one", ""), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending}})
	require.NoError(t, err)

	require.NoError(t, r.DeleteConnection(ctx, made.ID, connectionAudit(store.ActionConnectionDelete, "admin:ada", nil)))
	_, err = r.GetConnection(ctx, made.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = r.ConnectionSecret(ctx, made.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "gone with its connection")
	list, err := r.ListConnections(ctx, b.ID)
	require.NoError(t, err)
	assert.Empty(t, list)

	a, err := r.GetAsset(ctx, b, "files/one")
	require.NoError(t, err, "the asset stays")
	assert.Nil(t, a.ConnectionID, "its connection is NULL")
	_, _, _, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.ErrorIs(t, err, store.ErrNotFound, "and nothing finds it by the connection's id any more")
	byID, err := r.BundleByID(ctx, b.ID)
	require.NoError(t, err, "the bundle a connection is bound to, read by its id")
	assert.Equal(t, b.Slug, byID.Slug)
	_, err = r.BundleByID(ctx, "no-such-bundle")
	assert.ErrorIs(t, err, store.ErrNotFound)

	require.ErrorIs(t, r.DeleteConnection(ctx, made.ID, store.AuditRow{}), store.ErrNotFound)
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2, "the two of the doors; the asset's concept was written with no row, and the refused drop none")
	assert.Equal(t, store.ActionConnectionDelete, entries[1].Action)
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func theDueAreAPageOfTheActiveAlone(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	mk := func(title string, due time.Time, state string) *store.Connection {
		c := aConnection(b.ID, due)
		c.Title, c.State = title, state
		c, err := r.CreateConnection(ctx, c, connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
		require.NoError(t, err)
		return c
	}
	early := mk("Early", now.Add(-time.Hour), store.ConnectionActive)
	late := mk("Late", now.Add(-time.Minute), store.ConnectionActive)
	mk("Later", now.Add(time.Hour), store.ConnectionActive)
	mk("Paused", now.Add(-time.Hour), store.ConnectionPaused)
	mk("Refused", now.Add(-time.Hour), store.ConnectionRefused)

	due, err := r.ConnectionsDue(ctx, now, 0)
	require.NoError(t, err)
	require.Len(t, due, 2, "the active alone, by their next pass")
	assert.Equal(t, early.ID, due[0].ID)
	assert.Equal(t, late.ID, due[1].ID)
	due, err = r.ConnectionsDue(ctx, now, 1)
	require.NoError(t, err)
	require.Len(t, due, 1, "a page of one")
	assert.Equal(t, early.ID, due[0].ID)
	due, err = r.ConnectionsDue(ctx, now.Add(-2*time.Hour), 10)
	require.NoError(t, err)
	assert.Empty(t, due, "nothing due before the first")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aWakeMakesTheActiveOnesDueAtOnce(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	later := time.Now().Add(time.Hour)
	mk := func(title, state, provider string) *store.Connection {
		c := aConnection(b.ID, later)
		c.Title, c.State, c.Provider = title, state, provider
		c, err := r.CreateConnection(ctx, c, connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
		require.NoError(t, err)
		return c
	}
	first := mk("First", store.ConnectionActive, "dropbox")
	second := mk("Second", store.ConnectionActive, "dropbox")
	paused := mk("Paused", store.ConnectionPaused, "dropbox")
	refused := mk("Refused", store.ConnectionRefused, "dropbox")
	mk("Other", store.ConnectionActive, "gdrive")

	ofProvider, err := r.ConnectionsOfProvider(ctx, "dropbox")
	require.NoError(t, err)
	require.Len(t, ofProvider, 2, "the active ones of the provider alone, by id")
	assert.Equal(t, first.ID, ofProvider[0].ID)
	assert.Equal(t, second.ID, ofProvider[1].ID)
	ofProvider, err = r.ConnectionsOfProvider(ctx, "no-such-provider")
	require.NoError(t, err)
	assert.Empty(t, ofProvider)
	require.NoError(t, r.ConnectionFailed(ctx, second.ID, time.Minute))
	secondBefore, err := r.GetConnection(ctx, second.ID)
	require.NoError(t, err)

	n, err := r.WakeConnections(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, n, "no id named: nothing asked of the store that moves a row")
	n, err = r.WakeConnections(ctx, []int64{first.ID, second.ID, paused.ID, refused.ID, second.ID + 1000})
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the active alone, each once")

	before := time.Now().Add(-time.Minute)
	for _, id := range []int64{first.ID, second.ID} {
		got, err := r.GetConnection(ctx, id)
		require.NoError(t, err)
		assert.False(t, got.NextPassAt.Before(before), "due at once")
		assert.Equal(t, "", got.Cursor, "no cursor written")
	}
	got, err := r.GetConnection(ctx, second.ID)
	require.NoError(t, err)
	assert.Equal(t, secondBefore.Backoff, got.Backoff, "a wake forgives no failure")
	assert.WithinDuration(t, secondBefore.UpdatedAt, got.UpdatedAt, time.Second, "a wake is no change of the row")
	for _, id := range []int64{paused.ID, refused.ID} {
		got, err := r.GetConnection(ctx, id)
		require.NoError(t, err)
		assert.False(t, got.NextPassAt.Before(later.Add(-time.Minute)), "not woken")
	}
	// a wake, a sync now, stamp next_pass_at with the database's now(), kept to the millisecond: read a second later, never a hair before it
	due, err := r.ConnectionsDue(ctx, time.Now().Add(time.Second), 10)
	require.NoError(t, err)
	require.Len(t, due, 2, "the pass takes the woken two at its tick")
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 5, "the makes alone: a wake writes no row")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func theCursorMovesUnderTheCursorThePassRead(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	before := time.Now().Add(-time.Second)
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now()), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	require.NoError(t, r.ConnectionFailed(ctx, made.ID, time.Minute))

	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Minute)
	row := connectionAudit(store.ActionConnectionSync, "worker:connections", map[string]any{"changes": 3})
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "page-1", next, &row)
	require.NoError(t, err)
	require.True(t, landed, "the cursor was what the pass read")
	got, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, "page-1", got.Cursor)
	require.NotNil(t, got.CursorAt)
	assert.False(t, got.CursorAt.Before(before), "the cursor's instant is the server's clock")
	assert.Zero(t, got.Backoff, "a pass that lands has its failures forgotten")
	assert.True(t, got.NextPassAt.Equal(next))

	// A second replica's write of the same page: the cursor is no longer the one it read, so nothing moves and
	// nothing is recorded.
	landed, err = r.ConnectionSynced(ctx, made.ID, "", "page-1", next.Add(time.Hour), &row)
	require.NoError(t, err)
	assert.False(t, landed, "refused: another moved the cursor under it")
	got2, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, *got, *got2, "the row stands as the first left it")

	landed, err = r.ConnectionSynced(ctx, made.ID, "page-1", "page-2", next, nil)
	require.NoError(t, err)
	require.True(t, landed, "from the cursor that stands")
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2, "the make and the one pass that changed something; the refused write and the pass without changes none")
	assert.Equal(t, store.ActionConnectionSync, entries[1].Action)
	assert.Equal(t, "worker:connections", entries[1].Actor)
	assert.JSONEq(t, `{"changes":3}`, string(entries[1].Detail))

	_, err = r.ConnectionSynced(ctx, made.ID+100, "", "page-1", next, &row)
	require.NoError(t, err)
	entries, err = r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "an unknown id moves nothing and writes no row")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aRefusedPageGrowsTheFailures(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	due := time.Now().Add(-time.Hour)
	made, err := r.CreateConnection(ctx, aConnection(b.ID, due), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	before := time.Now()

	require.NoError(t, r.ConnectionFailed(ctx, made.ID, time.Minute))
	got, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Backoff)
	assert.Equal(t, "", got.Cursor, "the cursor stands where the last change that stood left it")
	assert.False(t, got.NextPassAt.Before(before.Add(59*time.Second)), "the next pass moved by the delay")
	require.NoError(t, r.ConnectionFailed(ctx, made.ID, 2*time.Minute))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, got.Backoff, "the failures in a row")

	require.NoError(t, r.ConnectionDue(ctx, made.ID))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), got.NextPassAt, time.Minute, "a hand's sync now: due at once")
	due2, err := r.ConnectionsDue(ctx, time.Now().Add(time.Second), 10)
	require.NoError(t, err)
	require.Len(t, due2, 1)

	require.NoError(t, r.ConnectionRefused(ctx, made.ID))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, store.ConnectionRefused, got.State)
	assert.Equal(t, 2, got.Backoff, "and the rest stands")
	due2, err = r.ConnectionsDue(ctx, time.Now().Add(time.Second), 10)
	require.NoError(t, err)
	assert.Empty(t, due2, "a refused connection is not followed")

	assert.ErrorIs(t, r.ConnectionFailed(ctx, made.ID+100, time.Minute), store.ErrNotFound)
	assert.ErrorIs(t, r.ConnectionRefused(ctx, made.ID+100), store.ErrNotFound)
	assert.ErrorIs(t, r.ConnectionDue(ctx, made.ID+100), store.ErrNotFound)
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the pass's writes record no row of their own")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func anIllFormedConnectionIsRefusedByName(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now()), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)

	ill := []*store.Connection{aConnection(b.ID, time.Now()), aConnection(b.ID, time.Now()), aConnection(b.ID, time.Now()),
		aConnection(b.ID, time.Now()), aConnection(b.ID, time.Now())}
	ill[0].State = "off"
	ill[1].Root = ""
	ill[2].MaxMB = 0
	ill[3].MimeTypes = []string{"pdf"}
	ill[4].Provider = ""
	for _, c := range ill {
		c.Title = "Another"
		_, err := r.CreateConnection(ctx, c, connectionSecret, store.AuditRow{})
		require.ErrorIs(t, err, store.ErrInvalidConnection, "refused before anything is sent")
	}
	_, err = r.CreateConnection(ctx, aConnection(b.ID, time.Now()), connectionSecret, store.AuditRow{})
	require.ErrorIs(t, err, store.ErrExists, "the title is the bundle's other connection's")
	_, err = r.CreateConnection(ctx, aConnection("no-such-base", time.Now()), connectionSecret, store.AuditRow{})
	require.Error(t, err, "an unknown base refuses the row")

	same := *made
	_, err = r.UpdateConnection(ctx, made.ID, &same, "", store.AuditRow{})
	require.NoError(t, err, "written over itself: no conflict with its own title")
	_, err = r.UpdateConnection(ctx, made.ID+100, &same, "", store.AuditRow{})
	require.ErrorIs(t, err, store.ErrNotFound)
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "the make and the one change; every refused write none")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func anAssetIsFoundByTheProvidersId(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/one", "one"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending}})
	require.NoError(t, err)

	a, path, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, "files/one", path)
	assert.Equal(t, 1, version)
	assert.Equal(t, "ext-1", a.ExternalID)
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, made.ID, *a.ConnectionID)

	_, _, _, err = r.AssetByExternal(ctx, made.ID, "ext-2")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, _, _, err = r.AssetByExternal(ctx, made.ID+100, "ext-1")
	require.ErrorIs(t, err, store.ErrNotFound)

	// The file's change: a new version under the same path, and the concept to the trash — the row is found as it
	// stands there, with the version a write of the path is checked against.
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/one", "one, changed"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
		MediaType: "application/pdf", Size: 15, State: store.AssetPending}})
	require.NoError(t, err)
	a, path, version, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, "files/one", path, "the path stands under a new version")
	assert.Equal(t, 2, version)
	assert.Equal(t, int64(15), a.Size)
	_, err = r.TrashConcept(ctx, b.ID, "files/one", store.WriteOptions{ExpectedVersion: version},
		store.AuditRow{Actor: "worker:connections", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	_, path, version, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err, "found in the trash too")
	assert.Equal(t, "files/one", path)
	assert.Equal(t, 2, version, "the trash hides the concept and writes no version")
}
