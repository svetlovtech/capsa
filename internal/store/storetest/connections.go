package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	t.Run("a listing's page marks its files, the absent are a page of the connection's alone, and a finished reconciliation clears the number", func(t *testing.T) {
		aListingsPageMarksItsFilesAndTheAbsentAreAPage(t, newStore)
		aGoneWriteUnderAnotherListingIsRefused(t, newStore)
		aGoneWriteOverATrashedGoneConceptAnswersUnchanged(t, newStore)
		aCreateAndARevivalAreHeldToTheListing(t, newStore)
		aFileOfADroppedConnectionIsClaimedByItsNextOne(t, newStore)
		aLiveWriteNamesItsFileUnderTheListing(t, newStore)
		aRevivedWriteNamesItsFileUnderTheListing(t, newStore)
		aHashAloneMakesTheRowNew(t, newStore)
		aRevivalWritesTheRowByItsFacts(t, newStore)
		anUnchangedWriteWritesItsRowWhereTheRowMoved(t, newStore)
		aStalePassKeepsTheNewerMark(t, newStore)
		aMarkIsANumberOfOneConnection(t, newStore)
		aTrashIsHeldToTheListing(t, newStore)
		aNumberAnEmptyListingTookIsNeverTakenAgain(t, newStore)
		aGoneRowOverALiveConceptIsAbsentWhateverItsMark(t, newStore)
		aBringBackLandsOnlyWhereTheRowIsStillGoneWithTheHashRead(t, newStore)
		aBringBackWithTheSameBodyIsRefusedWhereTheRowMoved(t, newStore)
	})
	t.Run("another root stands the cursor empty and the next pass due now; the same root keeps them", func(t *testing.T) {
		anotherRootIsAFirstPassAgain(t, newStore)
	})
	t.Run("a reconciliation keeps where the next pass starts; a listing's first page and another root stand it at the head", func(t *testing.T) {
		aReconciliationKeepsWhereTheNextPassStarts(t, newStore)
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
	_, err = r.ConnectionSynced(ctx, made.ID, "", "page-7", time.Now().Add(time.Hour), nil, nil)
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
	assert.Empty(t, got.Cursor, "another root is a first pass again: the cursor stands empty")
	assert.Equal(t, 1, got.Backoff, "the failures are the pass's alone to forget")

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
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "page-1", next, &row, nil)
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
	landed, err = r.ConnectionSynced(ctx, made.ID, "", "page-1", next.Add(time.Hour), &row, nil)
	require.NoError(t, err)
	assert.False(t, landed, "refused: another moved the cursor under it")
	got2, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, *got, *got2, "the row stands as the first left it")

	landed, err = r.ConnectionSynced(ctx, made.ID, "page-1", "page-2", next, nil, nil)
	require.NoError(t, err)
	require.True(t, landed, "from the cursor that stands")
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2, "the make and the one pass that changed something; the refused write and the pass without changes none")
	assert.Equal(t, store.ActionConnectionSync, entries[1].Action)
	assert.Equal(t, "worker:connections", entries[1].Actor)
	assert.JSONEq(t, `{"changes":3}`, string(entries[1].Detail))

	_, err = r.ConnectionSynced(ctx, made.ID+100, "", "page-1", next, &row, nil)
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

// aGoneWriteUnderAnotherListingIsRefused: an asset's write that names the connection's listing (UnderListing) lands
// only while the connection stands at that number — another answers ErrListingMoved, and neither the row nor the
// concept is written; under the number that stands it lands. A write that would send no row — the content is the
// concept's already — answers the guard alike; a page that did not land leaves its number zero.
func aGoneWriteUnderAnotherListingIsRefused(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2"} {
		connectionAsset(t, r, b, made.ID, ext)
	}
	gone := func(ext string) error {
		return goneUnderListing(r, b, made.ID, ext, 1)
	}
	stands := func(ext string) {
		t.Helper()
		a, _, version, err := r.AssetByExternal(ctx, made.ID, ext)
		require.NoError(t, err)
		assert.Equal(t, store.AssetPending, a.State, "the row of %s stands", ext)
		assert.Equal(t, 1, version, "the concept of %s was not written", ext)
	}

	// The connection reads no listing: a write naming a number is refused, and nothing of it landed.
	require.ErrorIs(t, gone("ext-1"), store.ErrListingMoved)
	stands("ext-1")

	// Under the number that stands the write lands — for a file the listing did not name; one it named is not
	// absent, and its gone-write answers ErrAssetNamed — and under one the connection left it is refused again.
	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Hour)
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", next, nil, &store.ListingPage{Start: true, IDs: []string{"ext-2"}})
	require.NoError(t, err)
	require.True(t, landed)
	require.ErrorIs(t, gone("ext-2"), store.ErrAssetNamed, "the page named ext-2: it is not absent")
	stands("ext-2")
	require.NoError(t, gone("ext-1"))
	a, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetGone, a.State)
	assert.Equal(t, 2, version)
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-1", "list-2", next, nil, &store.ListingPage{Start: true, IDs: []string{"ext-1"}})
	require.NoError(t, err)
	require.True(t, landed)
	require.ErrorIs(t, gone("ext-2"), store.ErrListingMoved)
	stands("ext-2")

	// The content of ext-1 is gone already: the write would send no row, and the guard answers as it does to one
	// that would — the number moved, and the concept stands at the version the landing write gave it.
	require.ErrorIs(t, gone("ext-1"), store.ErrListingMoved)
	a, _, version, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetGone, a.State)
	assert.Equal(t, 2, version)

	// A page that did not land — the cursor it was read from is gone — answers its number to nobody: zero stands.
	rival := &store.ListingPage{Start: true, IDs: []string{"ext-2"}}
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-1", "list-3", next, nil, rival)
	require.NoError(t, err)
	require.False(t, landed)
	assert.Equal(t, 0, rival.Number)
}

// aCreateAndARevivalAreHeldToTheListing: the guard stands before the lane is chosen, so the create lane's write and
// the revival lane's answer it as the changed and the unchanged lanes do. Under a number the connection left: a
// write of a file never taken makes no concept, and one that would bring a concept back from the trash leaves it
// there — ErrListingMoved, nothing written; under the number that stands both land.
func aCreateAndARevivalAreHeldToTheListing(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAsset(t, r, b, made.ID, "ext-1")
	page := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", time.Now().Add(time.Hour), nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	require.NoError(t, goneUnderListing(r, b, made.ID, "ext-1", page.Number))
	_, _, gone, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-1", store.WriteOptions{ExpectedVersion: gone}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)

	// The listing moved: a write under its old number is refused in the create lane and in the revival lane alike.
	next := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-1", "list-2", time.Now().Add(time.Hour), nil, next)
	require.NoError(t, err)
	require.True(t, landed)
	pending := func(ext, body string, listing int) error {
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+ext, body), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
			MediaType: "application/pdf", Size: 12, State: store.AssetPending, UnderListing: listing}})
		if err != nil {
			return fmt.Errorf("a pending write under the listing: %w", err)
		}
		return nil
	}
	require.ErrorIs(t, pending("ext-2", "ext-2", page.Number), store.ErrListingMoved, "the create lane")
	_, _, _, err = r.AssetByExternal(ctx, made.ID, "ext-2")
	require.ErrorIs(t, err, store.ErrNotFound, "no concept was made")
	require.ErrorIs(t, pending("ext-1", "gone", page.Number), store.ErrListingMoved, "the revival lane")
	_, err = r.GetConcept(ctx, b.ID, "files/ext-1")
	require.ErrorIs(t, err, store.ErrNotFound, "the concept stays in the trash")
	_, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, gone, version, "nothing was written")

	// Under the number that stands both land: the file is made, and the concept is brought back under its mark.
	require.NoError(t, pending("ext-2", "ext-2", next.Number))
	require.NoError(t, pending("ext-1", "gone", next.Number))
	_, _, version, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Greater(t, version, gone, "the revival is a write")
	_, err = r.GetConcept(ctx, b.ID, "files/ext-1")
	require.NoError(t, err, "live again")
}

// aFileOfADroppedConnectionIsClaimedByItsNextOne: a drop leaves the asset rows with no connection; a connection made
// again under the same title lists the same file, and its write — the concept's body the same, the unchanged lane —
// takes the row for the connection: found by its external id from then on, its mark the write's alone, never the
// dropped connection's number, which would stand against the new listing. An upload's row is left alone.
func aFileOfADroppedConnectionIsClaimedByItsNextOne(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	due := time.Now().Add(time.Hour)
	made, err := r.CreateConnection(ctx, aConnection(b.ID, due), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAsset(t, r, b, made.ID, "ext-1")
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "ext-1"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: 7}})
	require.NoError(t, err)
	require.NoError(t, r.DeleteConnection(ctx, made.ID, connectionAudit(store.ActionConnectionDelete, "admin:ada", nil)))

	// The same title again: its page's write finds the concept's body its own, and the row is the connection's.
	again, err := r.CreateConnection(ctx, aConnection(b.ID, due), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	_, _, _, err = r.AssetByExternal(ctx, again.ID, "ext-1")
	require.ErrorIs(t, err, store.ErrNotFound, "the dropped connection's row is nobody's")
	page := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err := r.ConnectionSynced(ctx, again.ID, "", "list-1", due, nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "ext-1"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: again.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: page.Number}})
	require.NoError(t, err)
	assert.False(t, res.Changed, "the concept was not written")
	a, _, version, err := r.AssetByExternal(ctx, again.ID, "ext-1")
	require.NoError(t, err, "the row is found by the connection and its external id")
	require.NotNil(t, a.ConnectionID)
	assert.Equal(t, again.ID, *a.ConnectionID)
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, 1, version, "the concept was not written")
	// The mark is the write's alone — the number the write names is the row's, so the file is not absent under the
	// listing that stands; the dropped connection's 7, kept, would stand against it and the file would be absent.
	assert.Empty(t, absentUnder(t, r, again.ID, page.Number, 10), "the row carries the write's number")
	_, _, _, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.ErrorIs(t, err, store.ErrNotFound, "and the dropped connection's still")
}

// aGoneWriteOverATrashedGoneConceptAnswersUnchanged: two replicas on one deletion. The first's gone-write lands and
// its trash follows; the second's — which read the file pending before — meets the concept in the trash holding the
// gone body already. It answers as a write that changes nothing: the version the deletion gave, no liveAgain and no
// row, so the concept is never brought back only to be put away again — it stays in the trash, the row gone.
func aGoneWriteOverATrashedGoneConceptAnswersUnchanged(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAsset(t, r, b, made.ID, "ext-1")
	first, err := goneWrite(r, b, made.ID, "ext-1", 0)
	require.NoError(t, err)
	require.True(t, first.Changed)
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-1", store.WriteOptions{ExpectedVersion: first.Version}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)
	before, _, err := r.Changes(ctx, 0, 100, nil)
	require.NoError(t, err)

	// The rival's gone-write, read pending before the deletion: the concept is in the trash with the gone body.
	again, err := goneWrite(r, b, made.ID, "ext-1", 0)
	require.NoError(t, err)
	assert.False(t, again.Changed, "nothing was written")
	assert.Equal(t, first.Version, again.Version, "the version the deletion gave stands")
	after, _, err := r.Changes(ctx, 0, 100, nil)
	require.NoError(t, err)
	assert.Len(t, after, len(before), "no row: neither a put nor a delete again")
	_, err = r.GetConcept(ctx, b.ID, "files/ext-1")
	require.ErrorIs(t, err, store.ErrNotFound, "the concept stays in the trash")
	a, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetGone, a.State)
	assert.Equal(t, first.Version, version)
}

// absentUnder answers the provider's ids of the absent under a number the caller names, from the head.
func absentUnder(t *testing.T, r store.Store, connID int64, listing, limit int) []string {
	t.Helper()
	absent, err := r.ConnectionAbsent(t.Context(), connID, listing, 0, limit)
	require.NoError(t, err)
	ids := make([]string, 0, len(absent))
	for i := range absent {
		ids = append(ids, absent[i].ExternalID)
	}
	return ids
}

// goneUnderListing is a pass's gone-write of an asset under the number the pass saw: the row gone, its concept
// written, refused by the store where the connection stands at another number. It is goneWrite's error alone.
func goneUnderListing(r store.Store, b *store.Bundle, connID int64, ext string, listing int) error {
	_, err := goneWrite(r, b, connID, ext, listing)
	return err
}

// goneWrite is the gone-write itself: the store's answer — changed, the version — where it lands.
func goneWrite(r store.Store, b *store.Bundle, connID int64, ext string, listing int) (store.UpsertConceptResult, error) {
	res, err := r.UpsertConceptIn(context.Background(), assetConcept(b.ID, "files/"+ext, "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: connID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
		MediaType: "application/pdf", Size: 12, State: store.AssetGone, UnderListing: listing}})
	if err != nil {
		return res, fmt.Errorf("gone %s under %d: %w", ext, listing, err)
	}
	return res, nil
}

// connectionAsset seeds an asset a pass took: pending, the connection's, under files/<ext>, the hash a source
// that gives none leaves empty.
func connectionAsset(t *testing.T, r store.Store, b *store.Bundle, connID int64, ext string) {
	t.Helper()
	connectionAssetHashed(t, r, b, connID, ext, "", store.AssetPending)
}

// connectionAssetHashed is connectionAsset with the source's hash and the state named.
func connectionAssetHashed(t *testing.T, r store.Store, b *store.Bundle, connID int64, ext, hash, state string) {
	t.Helper()
	_, err := r.UpsertConceptIn(t.Context(), assetConcept(b.ID, "files/"+ext, ext), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: connID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
		MediaType: "application/pdf", Size: 12, SourceHash: hash, State: state}})
	require.NoError(t, err)
}

// absentExts answers the provider's ids of the absent the store names under the connection's number, by their id
// from the head; an unknown connection has none.
func absentExts(t *testing.T, r store.Store, connID int64, limit int) []string {
	t.Helper()
	row, err := r.GetConnection(t.Context(), connID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	require.NoError(t, err)
	return absentExtsAfter(t, r, connID, row.Listing, 0, limit)
}

// absentExtsAfter answers the absent under a number the pass names, by their id past after.
func absentExtsAfter(t *testing.T, r store.Store, connID int64, listing int, after int64, limit int) []string {
	t.Helper()
	absent, err := r.ConnectionAbsent(t.Context(), connID, listing, after, limit)
	require.NoError(t, err)
	out := make([]string, 0, len(absent))
	for i := range absent {
		out = append(out, absent[i].ExternalID)
		assert.Equal(t, "files/"+absent[i].ExternalID, absent[i].Path)
	}
	return out
}

// aLiveWriteNamesItsFileUnderTheListing: a page's live write carries the listing the pass read the connection under
// (AssetInput.Listed) and the row is marked in the write — the file is not absent under that number — in the
// changed lane and in the unchanged one alike, each shown on a file that was absent before its write alone. A
// gone-write that selected the file a moment before finds the mark and answers ErrAssetNamed — the listing stands
// where it did — and nothing lands: neither the row nor the concept. A write that carries no number leaves the mark
// as it stands.
func aLiveWriteNamesItsFileUnderTheListing(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2"} {
		connectionAsset(t, r, b, made.ID, ext)
	}
	page := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", time.Now().Add(time.Hour), nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	require.Positive(t, page.Number)
	require.ElementsMatch(t, []string{"ext-1", "ext-2"}, absentExts(t, r, made.ID, 10), "the listing named neither file")
	live := func(ext, body string, listed int) {
		t.Helper()
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+ext, body), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
			MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: listed}})
		require.NoError(t, err)
	}
	stands := func(ext string) (string, int) {
		t.Helper()
		a, _, version, err := r.AssetByExternal(ctx, made.ID, ext)
		require.NoError(t, err)
		return a.State, version
	}

	// The unchanged lane, on a file absent before its write: ext-1's content is the seed's, and a write of it under
	// the number marks the row alone — no version.
	live("ext-1", "ext-1", page.Number)
	assert.Equal(t, []string{"ext-2"}, absentExts(t, r, made.ID, 10), "the unchanged lane marks: ext-1 is not absent")
	state, version := stands("ext-1")
	assert.Equal(t, store.AssetPending, state)
	assert.Equal(t, 1, version, "the unchanged lane writes no version")

	// The changed lane, on the other file absent before its write: a rival's live change names ext-2 under the
	// number its pass saw, and the file is not absent. The gone-write the reconciliation decided before it lands
	// nothing.
	live("ext-2", "changed", page.Number)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "a file a live change named under the listing is not absent")
	require.ErrorIs(t, goneUnderListing(r, b, made.ID, "ext-2", page.Number), store.ErrAssetNamed)
	state, version = stands("ext-2")
	assert.Equal(t, store.AssetPending, state, "the gone-write landed nothing")
	assert.Equal(t, 2, version, "the concept stands where the live write left it")

	// A write that carries no number leaves the mark; the unchanged lane keeps the one it carries.
	live("ext-1", "changed", 0)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "the mark stands")
	live("ext-1", "changed", page.Number)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "the unchanged lane keeps the mark")
}

// aStalePassKeepsTheNewerMark: a pass that read the connection under an old listing writes a file after a
// replacement listing marked it with its own number — in the changed lane and in the unchanged one. The row
// keeps the greater mark, the standing listing's: the file is not absent under it, and a gone-write under that
// listing is refused. A write under the standing number over an old mark takes it, in both lanes.
func aStalePassKeepsTheNewerMark(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2", "ext-3", "ext-4"} {
		connectionAsset(t, r, b, made.ID, ext)
	}
	next := time.Now().Add(time.Hour)
	first := &store.ListingPage{Start: true, IDs: []string{"ext-3", "ext-4"}}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", next, nil, first)
	require.NoError(t, err)
	require.True(t, landed)
	// The replacement listing marks ext-1 and ext-2 with its number; the stale pass still carries the first's.
	second := &store.ListingPage{Start: true, IDs: []string{"ext-1", "ext-2"}}
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-1", "list-2", next, nil, second)
	require.NoError(t, err)
	require.True(t, landed)
	require.Greater(t, second.Number, first.Number, "a number is never taken twice")
	live := func(ext, body string, listed int) {
		t.Helper()
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+ext, body), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
			MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: listed}})
		require.NoError(t, err)
	}

	// The stale pass's writes under the old number — a changed one and an unchanged one — leave the newer mark:
	// the file is named by the listing that stands, and its gone-write under that listing is refused.
	live("ext-1", "changed", first.Number)
	live("ext-2", "ext-2", first.Number)
	assert.Equal(t, []string{"ext-3", "ext-4"}, absentExts(t, r, made.ID, 10), "the newer listing named ext-1 and ext-2 alone")
	require.ErrorIs(t, goneUnderListing(r, b, made.ID, "ext-1", second.Number), store.ErrAssetNamed, "named by the listing that stands")

	// The standing number over an old mark is taken, in both lanes.
	live("ext-3", "ext-3", second.Number)
	live("ext-4", "changed", second.Number)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "a write under the standing number names its file")
}

// aMarkIsANumberOfOneConnection: a write moves a row to another connection — one path under two connections of a
// bundle — and the row's mark is the old connection's number, above the new connection's. Kept, it would stand
// against the new connection's listing, and the file would be asked as absent under it. The write's mark is
// taken: the file is named under the listing that stands, and its gone-write under it is refused.
func aMarkIsANumberOfOneConnection(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	next := time.Now().Add(time.Hour)
	made := make([]*store.Connection, 2)
	for i := range made {
		in := aConnection(b.ID, next)
		in.Title = []string{"Papers", "Photos"}[i] // a bundle's connections stand under their titles
		c, err := r.CreateConnection(ctx, in, connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
		require.NoError(t, err)
		made[i] = c
	}
	first, second := made[0], made[1]
	// The first connection's asset carries a number it took, above any the second's listing takes.
	_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "ext-1"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: first.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: 3}})
	require.NoError(t, err)
	page := &store.ListingPage{Start: true, IDs: []string{"ext-2"}}
	landed, err := r.ConnectionSynced(ctx, second.ID, "", "list-1", next, nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	require.Less(t, page.Number, 3, "the second connection's number stands under the first's mark")

	// The second connection's live write finds the concept the first's file stands at: the row moves to it.
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "changed"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: second.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: page.Number}})
	require.NoError(t, err)
	assert.Empty(t, absentExts(t, r, second.ID, 10), "the file is named under the second connection's listing: its mark is that connection's number")
	require.ErrorIs(t, goneUnderListing(r, b, second.ID, "ext-1", page.Number), store.ErrAssetNamed, "and its gone-write under that listing is refused")
}

// aTrashIsHeldToTheListing: the trash that finishes a deletion decided under a listing's number is held to it, as
// the gone-write was. The rows gone and their concepts live, a page's mark under the number since the selection —
// one no write carries, so the version did not move — refuses the trash (ErrAssetNamed): the concept is not
// trashed. Under another number the listing moved (ErrListingMoved); where the row is not marked the trash lands.
func aTrashIsHeldToTheListing(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2"} {
		connectionAsset(t, r, b, made.ID, ext)
	}
	next := time.Now().Add(time.Hour)
	first := &store.ListingPage{Start: true, IDs: []string{"ext-3"}}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", next, nil, first)
	require.NoError(t, err)
	require.True(t, landed)
	// The gone-writes landed and the trash after them did not: the rows gone, the concepts live.
	versions := map[string]int{}
	for _, ext := range []string{"ext-1", "ext-2"} {
		res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+ext, "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
			MediaType: "application/pdf", Size: 12, State: store.AssetGone}})
		require.NoError(t, err)
		versions[ext] = res.Version
	}
	// A page of the listing lands its mark on ext-1 alone — the write of a change the hash rule skipped.
	mark := &store.ListingPage{IDs: []string{"ext-1"}}
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-1", "list-2", next, nil, mark)
	require.NoError(t, err)
	require.True(t, landed)
	trash := func(ext string, listing int) error {
		_, err := r.TrashConcept(ctx, b.ID, "files/"+ext, store.WriteOptions{ExpectedVersion: versions[ext],
			Asset: &store.AssetInput{ConnectionID: made.ID, UnderListing: listing}}, store.AuditRow{Action: store.ActionConceptDelete})
		if err != nil {
			return fmt.Errorf("trash %s under %d: %w", ext, listing, err)
		}
		return nil
	}
	require.ErrorIs(t, trash("ext-1", first.Number), store.ErrAssetNamed, "named under the listing since the selection")
	_, err = r.GetConcept(ctx, b.ID, "files/ext-1")
	require.NoError(t, err, "the concept stays live")
	require.ErrorIs(t, trash("ext-1", first.Number+1), store.ErrListingMoved, "under another number nothing is trashed either")
	require.NoError(t, trash("ext-2", first.Number), "a row the page did not mark is trashed under the version")
	_, err = r.GetConcept(ctx, b.ID, "files/ext-2")
	require.ErrorIs(t, err, store.ErrNotFound, "the concept is in the trash")
}

// aRevivedWriteNamesItsFileUnderTheListing: a gone-write took the file — the row gone, the concept in the trash —
// and a live write of the content the concept holds brings it back under the listing's number: the revival lane
// marks the row as the other lanes do, so the file is not absent — not asked again, and not trashed a moment
// after it was made live.
func aRevivedWriteNamesItsFileUnderTheListing(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAsset(t, r, b, made.ID, "ext-1")
	page := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", time.Now().Add(time.Hour), nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	require.Positive(t, page.Number)
	require.Equal(t, []string{"ext-1"}, absentExts(t, r, made.ID, 10), "the listing did not name ext-1")

	// The gone-write lands and the concept goes to the trash after it: the deletion is whole, the file taken already.
	require.NoError(t, goneUnderListing(r, b, made.ID, "ext-1", page.Number))
	assert.Equal(t, []string{"ext-1"}, absentExts(t, r, made.ID, 10), "between its two writes the deletion is asked again")
	_, _, gone, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-1", store.WriteOptions{ExpectedVersion: gone}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "a gone asset whose concept is in the trash is taken already")

	// The content the concept holds, written under the number, brings it back: the version grows, the row carries
	// the number, and the turn after takes the file for absent no more.
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: page.Number}})
	require.NoError(t, err)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "a file a revival named under the listing is not absent")
	_, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Greater(t, version, gone, "the revival is a write")
	require.ErrorIs(t, goneUnderListing(r, b, made.ID, "ext-1", page.Number), store.ErrAssetNamed, "the row carries the number")
}

// aHashAloneMakesTheRowNew: a change whose hash alone differs builds the stored concept byte for byte — the name,
// the type, the size and the time are the body's; the hash is the row's — so the write takes the unchanged lane,
// and the file's row is decided by its facts under the concept's row. The write's hash the row's: nothing moves and
// the write writes no row to the feed; a row read with that hash stays read — the write's state alone sets nothing
// anew. Another hash: the row is set anew, pending with it, to be fetched again; the concept stands, no version.
func aHashAloneMakesTheRowNew(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAssetHashed(t, r, b, made.ID, "ext-1", "h1", store.AssetPending)
	connectionAssetHashed(t, r, b, made.ID, "ext-2", "h1", store.AssetRead)
	again := func(ext, hash string) (store.UpsertConceptResult, *store.Asset) {
		t.Helper()
		res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+ext, ext), b, "tok", store.WriteOptions{
			Audit: &store.AuditRow{Actor: "tok", Action: store.ActionAssetUpsert},
			Asset: &store.AssetInput{ConnectionID: made.ID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
				MediaType: "application/pdf", Size: 12, SourceHash: hash, State: store.AssetPending}})
		require.NoError(t, err)
		a, _, version, err := r.AssetByExternal(ctx, made.ID, ext)
		require.NoError(t, err)
		assert.Equal(t, res.Version, version, "the version the write answered is the row's")
		return res, a
	}
	// rows is the audit log's rows of one path — the feed hides a row that changed nothing, and these are the rows
	// that lane writes.
	rows := func(path string) int {
		t.Helper()
		entries, err := r.AuditAfter(ctx, 0, 500)
		require.NoError(t, err)
		n := 0
		for i := range entries {
			if entries[i].Path == path {
				n++
			}
		}
		return n
	}

	// The write's hash is the row's: nothing of the row moves — a file read stays read — and no row is written.
	before := rows("files/ext-1")
	res, a := again("ext-1", "h1")
	assert.False(t, res.Changed)
	assert.Equal(t, "h1", a.SourceHash)
	assert.Equal(t, before, rows("files/ext-1"), "nothing moved: the write writes no row")
	res, a = again("ext-2", "h1")
	assert.False(t, res.Changed)
	assert.Equal(t, store.AssetRead, a.State, "a row the write's hash made is the write's: its state alone sets nothing anew")
	assert.Equal(t, before, rows("files/ext-1"), "nothing moved here either")
	assert.Zero(t, rows("files/ext-2"), "the seed carries no row, and the write wrote none")

	// The hash alone differs: the row is set anew and the write's row stands in the feed; the concept's stands.
	res, a = again("ext-1", "h2")
	assert.False(t, res.Changed, "the concept is written not")
	assert.Equal(t, 1, res.Version, "no version")
	assert.Equal(t, "h2", a.SourceHash, "the row carries the write's hash")
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, before+1, rows("files/ext-1"), "the row was set anew: one row, the write's")
}

// aRevivalWritesTheRowByItsFacts: a gone-write took the files — the rows gone, their hashes cleared with them —
// and the concepts went to the trash after it; a pending write of the content a trashed concept holds brings it
// back, and the row is written by its facts as of a changed write: gone, it comes back pending — with the write's
// hash where the write carries one, with none where it carries none. The lane marked alone before: the concept
// was live over a row gone, and the file was never fetched.
func aRevivalWritesTheRowByItsFacts(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2"} {
		connectionAssetHashed(t, r, b, made.ID, ext, "h1", store.AssetPending)
	}
	gone := map[string]int{}
	for _, ext := range []string{"ext-1", "ext-2"} {
		// The gone-write lands and the concept goes to the trash after it.
		res, err := goneWrite(r, b, made.ID, ext, 0)
		require.NoError(t, err)
		gone[ext] = res.Version
		_, err = r.TrashConcept(ctx, b.ID, "files/"+ext, store.WriteOptions{ExpectedVersion: res.Version}, store.AuditRow{Action: store.ActionConceptDelete})
		require.NoError(t, err)
	}
	for _, tc := range []struct{ ext, hash string }{{"ext-1", "h2"}, {"ext-2", ""}} {
		res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+tc.ext, "gone"), b, "tok", store.WriteOptions{
			Audit: &store.AuditRow{Actor: "tok", Action: store.ActionAssetUpsert},
			Asset: &store.AssetInput{ConnectionID: made.ID, ExternalID: tc.ext, Kind: store.AssetConnection, Name: tc.ext, Path: "folder-1/" + tc.ext,
				MediaType: "application/pdf", Size: 12, SourceHash: tc.hash, State: store.AssetPending}})
		require.NoError(t, err)
		assert.True(t, res.Changed, "%s is live again", tc.ext)
		assert.Equal(t, gone[tc.ext]+1, res.Version, "%s: one version on", tc.ext)
		a, _, version, err := r.AssetByExternal(ctx, made.ID, tc.ext)
		require.NoError(t, err, "the row of %s is read again: its concept is live", tc.ext)
		assert.Equal(t, gone[tc.ext]+1, version)
		assert.Equal(t, store.AssetPending, a.State, "%s: a row gone comes back pending", tc.ext)
		assert.Equal(t, tc.hash, a.SourceHash, "%s: the row carries the write's hash", tc.ext)
		_, err = r.GetConcept(ctx, b.ID, "files/"+tc.ext)
		require.NoError(t, err, "the concept is live, not in the trash")
	}
}

// anUnchangedWriteWritesItsRowWhereTheRowMoved: a write of the connection kind that changes the concept nothing
// writes its audit row only where something of the file's row moved — a mark above the row's, a row claimed. A
// mark the row carries already moves nothing, and no row stands in the feed: a pass that read the connection under
// one listing and writes its files under it again leaves the feed to the changes. Every other unchanged write — an
// upload's, one that carries no asset — writes its row as it always did.
func anUnchangedWriteWritesItsRowWhereTheRowMoved(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	due := time.Now().Add(time.Hour)
	made, err := r.CreateConnection(ctx, aConnection(b.ID, due), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAsset(t, r, b, made.ID, "ext-1")
	page := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", due, nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	live := func(conn int64, listed int) {
		t.Helper()
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "ext-1"), b, "tok", store.WriteOptions{
			Audit: &store.AuditRow{Actor: "tok", Action: store.ActionAssetUpsert},
			Asset: &store.AssetInput{ConnectionID: conn, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
				MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: listed}})
		require.NoError(t, err)
	}
	// rows is the audit log's rows of one path, as the feed does not show a row that changed nothing.
	rows := func(path string) int {
		t.Helper()
		entries, err := r.AuditAfter(ctx, 0, 500)
		require.NoError(t, err)
		n := 0
		for i := range entries {
			if entries[i].Path == path {
				n++
			}
		}
		return n
	}

	// The mark equal — none, as the row stands — writes no row; a greater one writes one; the one the row carries
	// already writes none again.
	before := rows("files/ext-1")
	live(made.ID, 0)
	assert.Equal(t, before, rows("files/ext-1"), "the mark equal: no row")
	live(made.ID, page.Number)
	assert.Equal(t, before+1, rows("files/ext-1"), "a greater mark: one row")
	live(made.ID, page.Number)
	assert.Equal(t, before+1, rows("files/ext-1"), "the mark the row carries already: no row")

	// A row claimed — the connection dropped and made again under its title — is a move too: one row, with the
	// write's mark; and the same write under the row's new connection writes none.
	require.NoError(t, r.DeleteConnection(ctx, made.ID, connectionAudit(store.ActionConnectionDelete, "admin:ada", nil)))
	again, err := r.CreateConnection(ctx, aConnection(b.ID, due), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	live(again.ID, page.Number+1)
	assert.Equal(t, before+2, rows("files/ext-1"), "the row was claimed: one row")
	live(again.ID, page.Number+1)
	assert.Equal(t, before+2, rows("files/ext-1"), "nothing moved after the claim: no row")

	// An upload's unchanged write and one that carries no asset write their rows as they always did.
	put := func(o store.WriteOptions) {
		t.Helper()
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "notes/one", "one"), b, "tok", o)
		require.NoError(t, err)
	}
	audit := &store.AuditRow{Actor: "tok", Action: store.ActionFilePut}
	put(store.WriteOptions{Audit: audit, Asset: upload("notes/one", assetSum(1), 1, store.AssetRead)})
	before = rows("notes/one")
	put(store.WriteOptions{Audit: audit, Asset: upload("notes/one", assetSum(1), 1, store.AssetRead)})
	assert.Equal(t, before+1, rows("notes/one"), "an upload's unchanged write writes its row")
	put(store.WriteOptions{Audit: audit})
	assert.Equal(t, before+2, rows("notes/one"), "a write that carries no asset writes its row")
}

// aNumberAnEmptyListingTookIsNeverTakenAgain: a listing that named no file leaves no mark, and a replacement
// listing begun under a pass of it — by another root — would take its number from the marks alone. The number is
// the connection's to give once: the replacement takes another, and the stale pass's gone-writes — of the file the
// replacement named already and of the one it has not named yet — are refused, its end with them.
func aNumberAnEmptyListingTookIsNeverTakenAgain(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2"} {
		connectionAsset(t, r, b, made.ID, ext)
	}
	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Hour)

	// An empty listing, whole: its first page is its last, no file is marked, and both assets are absent from it.
	empty := &store.ListingPage{Start: true}
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", next, nil, empty)
	require.NoError(t, err)
	require.True(t, landed)
	absent, err := r.ConnectionAbsent(ctx, made.ID, empty.Number, 0, 16)
	require.NoError(t, err)
	require.Len(t, absent, 2, "the stale pass's page, read under the empty listing's number")

	// Another root begins the replacement listing under that pass; its first page names the first asset alone.
	other := aConnection(b.ID, next)
	other.Root = "folder-2"
	_, err = r.UpdateConnection(ctx, made.ID, other, "", store.AuditRow{Action: store.ActionConnectionUpdate})
	require.NoError(t, err)
	replacement := &store.ListingPage{Start: true, IDs: []string{"ext-1"}}
	landed, err = r.ConnectionSynced(ctx, made.ID, "", "list-1", next, nil, replacement)
	require.NoError(t, err)
	require.True(t, landed)
	require.NotEqual(t, empty.Number, replacement.Number, "a number an empty listing took is never taken again")

	// The stale pass's gone-writes land under neither: of the file the replacement named and of the one it did not.
	for _, ext := range []string{"ext-1", "ext-2"} {
		require.ErrorIs(t, goneUnderListing(r, b, made.ID, ext, empty.Number), store.ErrListingMoved)
		a, _, version, err := r.AssetByExternal(ctx, made.ID, ext)
		require.NoError(t, err)
		assert.Equal(t, store.AssetPending, a.State, "the row of %s stands", ext)
		assert.Equal(t, 1, version, "the concept of %s was not written", ext)
	}

	// Its end is refused too; the replacement's own gone-write lands under its number.
	require.ErrorIs(t, r.ConnectionReconciled(ctx, made.ID, empty.Number, 0, nil), store.ErrNotFound)
	require.NoError(t, goneUnderListing(r, b, made.ID, "ext-2", replacement.Number))
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aListingsPageMarksItsFilesAndTheAbsentAreAPage(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2", "ext-3"} {
		connectionAsset(t, r, b, made.ID, ext)
	}

	// A page of a change log marks nothing: no listing is being read.
	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Hour)
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "page-1", next, nil, nil)
	require.NoError(t, err)
	require.True(t, landed)
	got, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Zero(t, got.Listing)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "a connection reading no listing has none absent")

	// The listing's first page grows the number and marks the files it names — an id it names that is not there
	// writes nothing; a second replica's write of the same page marks nothing.
	landed, err = r.ConnectionSynced(ctx, made.ID, "page-1", "list-1", next, nil, &store.ListingPage{Start: true, IDs: []string{"ext-1", "ext-2", "ext-none"}})
	require.NoError(t, err)
	require.True(t, landed)
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Listing, "a listing's first page grows the number by one")
	assert.Equal(t, []string{"ext-3"}, absentExts(t, r, made.ID, 10))
	assert.Equal(t, []string{"ext-3"}, absentExts(t, r, made.ID, 1), "a page of one is one row, by the id")
	landed, err = r.ConnectionSynced(ctx, made.ID, "page-1", "list-9", next, nil, &store.ListingPage{IDs: []string{"ext-3"}})
	require.NoError(t, err)
	assert.False(t, landed, "another replica kept the page first")
	assert.Equal(t, []string{"ext-3"}, absentExts(t, r, made.ID, 10), "a replica that kept not the page marks nothing")
	assert.Empty(t, absentExts(t, r, made.ID+100, 10), "an unknown connection has none")

	// A page of the listing after its first marks and does not grow.
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-1", "list-2", next, nil, &store.ListingPage{IDs: []string{"ext-3"}})
	require.NoError(t, err)
	require.True(t, landed)
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Listing)
	assert.Empty(t, absentExts(t, r, made.ID, 10))

	// The reconciliation ends where none is absent: the number is cleared, and the row it is given is written.
	before := time.Now().Add(-time.Second)
	row := connectionAudit(store.ActionConnectionSync, "worker:connection", map[string]any{"gone": 1})
	// Under another number the end is refused by name, and nothing moves: the listing was begun again under the pass.
	require.ErrorIs(t, r.ConnectionReconciled(ctx, made.ID, got.Listing+1, 0, &row), store.ErrNotFound)
	// The page is asked past an id: the one behind a refused is reached.
	behind, err := r.ConnectionAbsent(ctx, made.ID, got.Listing, 0, 10)
	require.NoError(t, err)
	require.Empty(t, behind, "nothing is absent under the number once every file is marked")
	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, got.Listing, 0, &row))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Zero(t, got.Listing, "the number is cleared where none is absent")
	assert.Zero(t, got.After, "and where the next pass starts is the head")
	assert.False(t, got.UpdatedAt.Before(before))
	entries, err := r.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2, "the make and the pass's row; the marks none")
	assert.Equal(t, store.ActionConnectionSync, entries[1].Action)

	// A new listing names one file: the two it does not name are absent — their marks are the listing before's,
	// a number the new one never takes again: it is one above the greatest mark on the connection's assets. A page
	// of one leaves one — the number stands, the next pass due at once, the row written; the ones left gone are
	// not absent, and the number is cleared.
	landed, err = r.ConnectionSynced(ctx, made.ID, "list-2", "list-3", next, nil, &store.ListingPage{Start: true, IDs: []string{"ext-1"}})
	require.NoError(t, err)
	require.True(t, landed)
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	number := got.Listing
	assert.Equal(t, []string{"ext-2", "ext-3"}, absentExts(t, r, made.ID, 10))
	assert.Equal(t, []string{"ext-2"}, absentExts(t, r, made.ID, 1))
	behind, err = r.ConnectionAbsent(ctx, made.ID, number, 0, 1)
	require.NoError(t, err)
	past := absentExtsAfter(t, r, made.ID, number, behind[0].ID, 10)
	assert.Equal(t, []string{"ext-3"}, past, "the page after the first row's id is the one behind it")
	assert.Empty(t, absentExtsAfter(t, r, made.ID, number+1, 0, 10), "under another number nothing is absent")
	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, number, behind[0].ID, &row))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, got.Listing, "never a number an old mark holds: one above the greatest, and it stands where one is absent still")
	assert.Equal(t, behind[0].ID, got.After, "and so does the id the next pass asks the absent past")
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Second)), "due at once: the next pass takes the rest")
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-2", "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-2", Kind: store.AssetConnection, Name: "ext-2", Path: "folder-1/ext-2",
		MediaType: "application/pdf", Size: 12, State: store.AssetGone}})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-3", "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-3", Kind: store.AssetConnection, Name: "ext-3", Path: "folder-1/ext-3",
		MediaType: "application/pdf", Size: 12, State: store.AssetGone}})
	require.NoError(t, err)
	// A gone asset whose concept is live is absent still: the write that set the row gone landed and the trash
	// after it did not — the deletion is asked again until it is whole. One whose concept is in the trash is taken.
	assert.Equal(t, []string{"ext-2", "ext-3"}, absentExts(t, r, made.ID, 10))
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-2", store.WriteOptions{}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)
	assert.Equal(t, []string{"ext-3"}, absentExts(t, r, made.ID, 10), "a gone asset whose concept is in the trash is not absent")
	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, number, behind[0].ID, nil))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, number, got.Listing, "the number stands while a deletion is not whole, and the pass is due at once")
	assert.Equal(t, behind[0].ID, got.After, "and where the next pass starts")
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Second)))
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-3", store.WriteOptions{}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)
	assert.Empty(t, absentExts(t, r, made.ID, 10), "a gone asset is not absent")
	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, number, behind[0].ID, nil))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Zero(t, got.Listing)
	assert.Zero(t, got.After, "cleared with the number: the next listing is asked from the head")

	err = r.ConnectionReconciled(ctx, made.ID+100, 0, 0, nil)
	require.ErrorIs(t, err, store.ErrNotFound, "an unknown id is refused by name")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aReconciliationKeepsWhereTheNextPassStarts(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	for _, ext := range []string{"ext-1", "ext-2", "ext-3"} {
		connectionAsset(t, r, b, made.ID, ext)
	}
	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Hour)
	land := func(listing *store.ListingPage) {
		t.Helper()
		row, err := r.GetConnection(ctx, made.ID)
		require.NoError(t, err)
		landed, err := r.ConnectionSynced(ctx, made.ID, row.Cursor, "list-"+row.Cursor, next, nil, listing)
		require.NoError(t, err)
		require.True(t, landed)
	}

	// The listing names one file: the other two are absent. The turn that ends by its bound hands the id of the
	// first, and the row keeps it beside the number that stands.
	land(&store.ListingPage{Start: true, IDs: []string{"ext-1"}})
	first, _, _, err := r.AssetByExternal(ctx, made.ID, "ext-2")
	require.NoError(t, err)
	last, _, _, err := r.AssetByExternal(ctx, made.ID, "ext-3")
	require.NoError(t, err)
	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, 1, first.ID, nil))
	got, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Listing)
	assert.Equal(t, first.ID, got.After, "the next pass asks the absent past the id the turn looked at")

	// A page of the listing after its first moves neither.
	land(&store.ListingPage{IDs: []string{"ext-1"}})
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, got.After)

	// A listing's first page stands it at the head beside the new number: nothing of that listing is passed over.
	land(&store.ListingPage{Start: true, IDs: []string{"ext-1", "ext-2"}})
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, got.Listing)
	assert.Zero(t, got.After)
	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, 2, last.ID, nil))
	got, err = r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, last.ID, got.After)

	// Another root: the listing left behind stands for nothing, and the reconciliation starts from the head.
	other := aConnection(b.ID, next)
	other.Root = "folder-2"
	got, err = r.UpdateConnection(ctx, made.ID, other, "", store.AuditRow{Action: store.ActionConnectionUpdate})
	require.NoError(t, err)
	assert.Zero(t, got.Listing)
	assert.Zero(t, got.After)
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func anotherRootIsAFirstPassAgain(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Hour)
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "page-1", next, nil, nil)
	require.NoError(t, err)
	require.True(t, landed)

	// The same root: the cursor, its instant and the next pass are the pass's.
	same := aConnection(b.ID, next)
	same.Root, same.Cursor, same.CursorAt = "folder-1", "page-1", nil
	got, err := r.UpdateConnection(ctx, made.ID, same, "", store.AuditRow{Action: store.ActionConnectionUpdate})
	require.NoError(t, err)
	assert.Equal(t, "page-1", got.Cursor)
	assert.True(t, next.Equal(got.NextPassAt), "the same root moves nothing of the pass")

	// Another root: a first pass again — the cursor empty, its instant NULL, the next pass now.
	before := time.Now().Add(-time.Second)
	other := aConnection(b.ID, next)
	other.Root = "folder-2"
	got, err = r.UpdateConnection(ctx, made.ID, other, "", store.AuditRow{Action: store.ActionConnectionUpdate})
	require.NoError(t, err)
	assert.Empty(t, got.Cursor)
	assert.Nil(t, got.CursorAt)
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Second)), "due at once")
	assert.False(t, got.NextPassAt.Before(before))
}

// aGoneRowOverALiveConceptIsAbsentWhateverItsMark: a row gone over a concept still live is absent under the listing
// that named it too — the write-back a page's mark asked for was refused, and the deletion is asked again until it
// is whole — so the number stands on the connection. A trash under the number is refused as named, as ever: the
// mark is the listing's, and the pass writes the file back.
func aGoneRowOverALiveConceptIsAbsentWhateverItsMark(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAssetHashed(t, r, b, made.ID, "ext-1", "h1", store.AssetPending)
	next := time.Now().UTC().Truncate(time.Millisecond).Add(time.Hour)
	landed, err := r.ConnectionSynced(ctx, made.ID, "", "list-1", next, nil, &store.ListingPage{Start: true, IDs: []string{"ext-1"}})
	require.NoError(t, err)
	require.True(t, landed, "the listing's first page landed")
	_, err = goneWrite(r, b, made.ID, "ext-1", 0)
	require.NoError(t, err, "the row is gone and its concept live, the mark the listing's")

	absent, err := r.ConnectionAbsent(ctx, made.ID, 1, 0, 16)
	require.NoError(t, err)
	require.Len(t, absent, 1, "gone over a live concept, the file is absent whatever its mark")
	assert.Equal(t, "ext-1", absent[0].ExternalID)

	require.NoError(t, r.ConnectionReconciled(ctx, made.ID, 1, 0, nil))
	got, err := r.GetConnection(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Listing, "one is absent still: the number stands")

	// The trash-refusal guard stands: under the number the mark refuses the trash, and the pass brings the file back.
	a, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	require.Equal(t, store.AssetGone, a.State)
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-1", store.WriteOptions{ExpectedVersion: version,
		Asset: &store.AssetInput{ConnectionID: made.ID, UnderListing: 1}}, store.AuditRow{Action: store.ActionConceptDelete})
	require.ErrorIs(t, err, store.ErrAssetNamed)
}

// aBringBackLandsOnlyWhereTheRowIsStillGoneWithTheHashRead: a write that brings a file back (AssetInput.BringBack)
// was decided on a row read gone with the write's source hash. It lands where the row still stands so, and is
// refused with ErrAssetMoved — nothing landing, no row of the feed — where a write set the row since: a change
// under another hash. The hash read before that write is never written over it.
func aBringBackLandsOnlyWhereTheRowIsStillGoneWithTheHashRead(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	connectionAssetHashed(t, r, b, made.ID, "ext-1", "h1", store.AssetPending)
	_, err = goneWrite(r, b, made.ID, "ext-1", 0)
	require.NoError(t, err)
	back := func(hash string) error {
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "ext-1"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
			MediaType: "application/pdf", Size: 12, SourceHash: hash, State: store.AssetPending, BringBack: true}})
		if err != nil {
			return fmt.Errorf("bring back under %s: %w", hash, err)
		}
		return nil
	}
	// The rival's change lands after the read: the file under another hash.
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/ext-1", "ext-1: changed"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "ext-1", Path: "folder-1/ext-1",
		MediaType: "application/pdf", Size: 12, SourceHash: "h2", State: store.AssetPending}})
	require.NoError(t, err)
	before, _, _, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	changes, _, err := r.Changes(ctx, 0, 100, nil)
	require.NoError(t, err)

	require.ErrorIs(t, back("h1"), store.ErrAssetMoved, "the row is no longer gone with the hash the write read")
	after, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, "h2", after.SourceHash, "the hash read before the change is not written over it")
	assert.Equal(t, store.AssetPending, after.State)
	assert.Equal(t, store.AssetPending, before.State)
	fed, _, err := r.Changes(ctx, 0, 100, nil)
	require.NoError(t, err)
	assert.Len(t, fed, len(changes), "no row: nothing landed")
	current, err := r.GetConcept(ctx, b.ID, "files/ext-1")
	require.NoError(t, err)
	assert.Equal(t, version, current.Version, "the concept stands as the change wrote it")

	// Gone again — the gone-write carries no hash, and a row that gives none is brought back alike — the row is as a
	// bring-back reads it: the write lands.
	_, err = goneWrite(r, b, made.ID, "ext-1", 0)
	require.NoError(t, err)
	require.NoError(t, back(""))
	after, _, _, err = r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetPending, after.State, "the file is brought back")
	assert.Empty(t, after.SourceHash, "with the hash the write carried, the row's")
}

// aBringBackWithTheSameBodyIsRefusedWhereTheRowMoved: the bring-back's guard in the lanes the changed one does not
// take. A rival's write brought the file back under another hash, and the concept's body is the bring-back's own, so
// the write would change nothing but the row — and the row would take the hash read before the rival's write.
// Unchanged, and over a concept in the trash that holds the body (the revival lane), the write is refused with
// ErrAssetMoved and nothing lands: the concept is not revived over the rival's row. A row still gone with the hash
// the write carries lands in the revival lane as before.
func aBringBackWithTheSameBodyIsRefusedWhereTheRowMoved(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret, store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	live := func(ext, hash string, back bool) error {
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/"+ext, ext), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: ext, Kind: store.AssetConnection, Name: ext, Path: "folder-1/" + ext,
			MediaType: "application/pdf", Size: 12, SourceHash: hash, State: store.AssetPending, BringBack: back}})
		if err != nil {
			return fmt.Errorf("the live write of %s under %s: %w", ext, hash, err)
		}
		return nil
	}

	// Unchanged: the row was read gone with h1 over the live body; the rival's write set it pending under h2.
	connectionAssetHashed(t, r, b, made.ID, "ext-1", "h1", store.AssetGone)
	require.NoError(t, live("ext-1", "h2", false))
	before, _, version, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	require.Equal(t, "h2", before.SourceHash, "the rival's write set the row")
	changes, _, err := r.Changes(ctx, 0, 100, nil)
	require.NoError(t, err)

	require.ErrorIs(t, live("ext-1", "h1", true), store.ErrAssetMoved, "unchanged: the row is no longer gone with the hash the write read")
	after, _, _, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, "h2", after.SourceHash, "the hash read before the rival's write is not written over it")
	assert.Equal(t, store.AssetPending, after.State)
	current, err := r.GetConcept(ctx, b.ID, "files/ext-1")
	require.NoError(t, err)
	assert.Equal(t, version, current.Version, "the concept stands as the rival's write left it")
	fed, _, err := r.Changes(ctx, 0, 100, nil)
	require.NoError(t, err)
	assert.Len(t, fed, len(changes), "no row: nothing landed")

	// The revival lane: the concept in the trash holds the bring-back's body, and the row is the rival's.
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-1", store.WriteOptions{ExpectedVersion: version}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)
	require.ErrorIs(t, live("ext-1", "h1", true), store.ErrAssetMoved, "the revival lane: the row is the rival's")
	_, err = r.GetConcept(ctx, b.ID, "files/ext-1")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing landed: the concept stands in the trash")
	after, _, afterVersion, err := r.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, "h2", after.SourceHash)
	assert.Equal(t, version, afterVersion)

	// A row still gone with the hash the write carries: the revival lane brings the concept back with its file.
	connectionAssetHashed(t, r, b, made.ID, "ext-2", "h1", store.AssetGone)
	_, _, version, err = r.AssetByExternal(ctx, made.ID, "ext-2")
	require.NoError(t, err)
	_, err = r.TrashConcept(ctx, b.ID, "files/ext-2", store.WriteOptions{ExpectedVersion: version}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err)
	require.NoError(t, live("ext-2", "h1", true))
	_, err = r.GetConcept(ctx, b.ID, "files/ext-2")
	require.NoError(t, err, "the concept is live again")
	after, _, _, err = r.AssetByExternal(ctx, made.ID, "ext-2")
	require.NoError(t, err)
	assert.Equal(t, store.AssetPending, after.State, "the file is brought back")
	assert.Equal(t, "h1", after.SourceHash)
}
