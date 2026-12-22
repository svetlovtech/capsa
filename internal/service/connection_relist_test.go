package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/gdrive/gdrivetest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The two rows one turn may write — the head's reconcile and the provider's page — and the turn a change of the
// log ends on: a deletion a lease of another token refuses is read again, not passed by its cursor.

// connectionSyncRows answers the rows of the connection passes so far — their detail alone — oldest first.
func connectionSyncRows(t *testing.T, f *connectionFixture) []map[string]any {
	t.Helper()
	entries, err := f.repo.AuditAfter(t.Context(), 0, 500)
	require.NoError(t, err)
	out := []map[string]any{}
	for _, e := range entries {
		if e.Action != store.ActionConnectionSync {
			continue
		}
		detail := map[string]any{}
		require.NoError(t, json.Unmarshal(e.Detail, &detail), "the row's detail is a JSON object")
		out = append(out, detail)
	}
	return out
}

// A turn whose head takes a page of the absent away and then reads the provider's page writes the reconcile's row
// once: the head's counts are not written again on the page's row, which is the page's alone — and is none where
// the page changed nothing. The page of two makes three absent more than one page, and the last one less than a
// whole one, so the turn goes on to the provider.
func TestConnectionPassCountsTheHeadsAbsentOnItsRowAlone(t *testing.T) {
	f := newConnectionFixture(t)
	f.svc.cfg.ConnectionPage = 2
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a"), rivalFile("b")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("c"), rivalFile("d")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
		func() ([]source.Change, string, error) { return nil, "log-1", nil },
	}
	row := c
	for range 3 {
		_, status, err := f.svc.passConnection(t.Context(), f.repo, row)
		require.NoError(t, err)
		require.Equal(t, "", status)
		row, err = f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
	}
	require.Equal(t, 2, row.Listing, "the relist's number stands: more absent than a page")
	rows := connectionSyncRows(t, f)
	require.Len(t, rows, 3, "the first listing's two pages, and the relist's page that took a page of the absent away")
	require.Equal(t, float64(2), rows[2]["gone"], "the relist's row: a page of two taken")
	rival.seen = 3

	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Gone: 1}, counts, "the head took the last absent away; the page changed nothing")
	assert.Equal(t, 4, rival.seen, "a page short of the whole is not the turn's end: the provider is asked")
	rows = connectionSyncRows(t, f)
	require.Len(t, rows, 4, "the head's row alone: the page that changed nothing writes none")
	assert.Equal(t, float64(1), rows[3]["gone"], "the head's count, once")
	assert.NotContains(t, rows[3], "relisted")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, "log-1", row.Cursor, "the provider's page's cursor is kept")
	assert.Equal(t, 0, row.Listing, "none is absent: the number is cleared")
}

// A deletion of the change log whose gone-write a lease of another token refuses ends the turn: the cursor stands,
// no failure is recorded, and the next turn reads the page again — once the lease is released the deletion lands.
// The cursor passes a change once, so a lease there is no rule's refusal to skip by; the reconciliation alone goes
// on past one.
func TestConnectionPassReadsAgainADeletionARefusalKeeps(t *testing.T) {
	f := newConnectionFixture(t)
	f.fake.SetList(map[string]gdrivetest.ListPage{"": {Files: []gdrivetest.File{f.driveFile("f1", "notes.txt", "12", "aa")}}})
	c := f.connect(t)
	_, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	_, p, _ := f.asset(t, c.ID, "f1")
	_, _, err = f.svc.PutConcept(t.Context(), f.tok, f.slug, p, "---\ntype: Task\ntitle: f1\nstatus: open\n---\nwork\n")
	require.NoError(t, err)
	concept, err := f.repo.GetConcept(t.Context(), c.BundleID, p)
	require.NoError(t, err)
	_, ok, err := f.repo.ClaimTaskRowBy(t.Context(), concept.ID, "another-token", store.Claimant{Holder: "another", Session: "session-1"}, time.Hour)
	require.NoError(t, err)
	require.True(t, ok, "the task is claimed by another token")

	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	before := row.Cursor
	f.now = row.NextPassAt.Add(time.Second)
	f.fake.SetPages(map[string]gdrivetest.Page{
		"start-1": {Changes: []gdrivetest.Entry{{FileID: "f1", Removed: true}}, NewStart: "ns-1"},
	})
	_, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.Error(t, err, "the turn ends on the lease: the deletion is not skipped")
	assert.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Equal(t, "", status)
	a, _, _ := f.asset(t, c.ID, "f1")
	assert.Equal(t, store.AssetPending, a.State, "the asset is left as it stands")
	_, err = f.repo.GetConcept(t.Context(), c.BundleID, p)
	require.NoError(t, err, "and its concept is not in the trash")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, before, row.Cursor, "the cursor is not moved past the deletion")
	assert.Equal(t, 0, row.Backoff, "and no failure is recorded")

	released, err := f.repo.ReleaseTaskLease(t.Context(), c.BundleID, concept.ID, "another-token")
	require.NoError(t, err)
	require.True(t, released)
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Gone: 1}, counts, "the page is read again, and the deletion lands")
	a, _, _ = f.asset(t, c.ID, "f1")
	assert.Equal(t, store.AssetGone, a.State)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, `{"k":"chg","p":"ns-1"}`, row.Cursor)
}

// rivalTurns runs the turns that read the rival's pages, each due at once.
func rivalTurns(t *testing.T, f *connectionFixture, c *store.Connection, turns int) *store.Connection {
	t.Helper()
	row := c
	for range turns {
		_, status, err := f.svc.passConnection(t.Context(), f.repo, row)
		require.NoError(t, err)
		require.Equal(t, "", status)
		row, err = f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		f.now = row.NextPassAt.Add(time.Second)
	}
	return row
}

// A page of one and two absent, the first refused by a lease of another token: the turn goes on past the refused
// and takes the one behind it — asked again from the id that follows — and the refused is asked again at the next
// turn, from the head.
func TestConnectionPassTakesTheAbsentBehindARefusedOne(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("c")}, source.WrapListing("c3", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 3)
	_, pb, _ := f.asset(t, c.ID, "id:b")
	_, _, err = f.svc.PutConcept(t.Context(), f.tok, f.slug, pb, "---\ntype: Task\ntitle: b\nstatus: open\n---\nwork\n")
	require.NoError(t, err)
	concept, err := f.repo.GetConcept(t.Context(), c.BundleID, pb)
	require.NoError(t, err)
	_, ok, err := f.repo.ClaimTaskRowBy(t.Context(), concept.ID, "another-token", store.Claimant{Holder: "another", Session: "session-1"}, time.Hour)
	require.NoError(t, err)
	require.True(t, ok)

	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Gone: 1}, counts, "a is named again and stands, the refused is left, and the one behind it is gone")
	b, _, _ := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetPending, b.State, "the refused absent is left as it stands")
	d, _, _ := f.asset(t, c.ID, "id:c")
	assert.Equal(t, store.AssetGone, d.State, "the absent behind the refused is taken all the same")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, row.Listing, "the number stands: the refused is asked again")
}

// A listing begun again under a pass — another replica lands the replacement's first page between the row the
// pass read and its reconcile — reconciles nothing: the files the replacement has not named yet are not absent,
// the turn ends as skipped, and no row of the pass is written.
func TestConnectionPassReconcilesNothingUnderAListingBegunAgain(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("c")}, source.WrapListing("c3", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 3)
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, counts.Gone, "the relist names a alone: the first absent is taken, and the page is full")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	require.Equal(t, 2, row.Listing)
	before := len(connectionSyncRows(t, f))

	// The rival lands the replacement listing's first page under the cursor the pass read.
	landed, err := f.repo.ConnectionSynced(t.Context(), c.ID, row.Cursor, source.WrapListing("x1", true, false), time.Now(), nil,
		&store.ListingPage{Start: true, IDs: []string{"id:a"}})
	require.NoError(t, err)
	require.True(t, landed)

	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "skipped", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	a, _, _ := f.asset(t, c.ID, "id:c")
	assert.Equal(t, store.AssetPending, a.State, "a file the replacement has not named yet is not absent")
	after, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, after.Listing, "the replacement's number stands")
	assert.Equal(t, source.WrapListing("x1", true, false), after.Cursor, "and its cursor")
	assert.Len(t, connectionSyncRows(t, f), before, "the stale pass wrote no row")
}

// landedBetween is the store of a pass whose page of the absent is followed by what a rival does before the pass
// reads a row of it.
type landedBetween struct {
	store.Store
	after func()
}

func (s *landedBetween) ConnectionAbsent(ctx context.Context, id int64, listing int, after int64, limit int) ([]store.AbsentAsset, error) {
	page, err := s.Store.ConnectionAbsent(ctx, id, listing, after, limit)
	if err == nil && len(page) > 0 {
		s.after()
	}
	return page, err
}

// The rival lands the replacement listing's first page between the pass's selection of an absent asset and its
// gone-write: the write was decided under the number the pass saw, the connection stands at another, and the
// store refuses it — the concept is not written and not trashed, the asset stands, the turn ends skipped and no
// row is written.
func TestConnectionPassGoneWriteLandsUnderTheNumberThePassSaw(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("c")}, source.WrapListing("c3", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 3)
	// The fourth turn reads the relist: a alone, under a new number; its end takes the first absent — b — away, and
	// the page is full: c is left for the stale pass's.
	relister, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, relister.Gone)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	require.Equal(t, 2, row.Listing)
	before := len(connectionSyncRows(t, f))

	// The rival lands the replacement listing's first page — a alone — under the stale pass's selection of c.
	landed := false
	between := &landedBetween{Store: f.repo, after: func() {
		landed = true
		ok, err := f.repo.ConnectionSynced(t.Context(), c.ID, row.Cursor, source.WrapListing("x1", true, false), time.Now(), nil,
			&store.ListingPage{Start: true, IDs: []string{"id:a"}})
		require.NoError(t, err)
		require.True(t, ok)
	}}
	counts, status, err := f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.True(t, landed, "the pass selected an absent asset")
	assert.Equal(t, "skipped", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	a, cp, v := f.asset(t, c.ID, "id:c")
	assert.NotEqual(t, store.AssetGone, a.State, "the file the replacement has not named yet stands")
	assert.Equal(t, 1, v, "its concept was not written and not trashed")
	concept, err := f.repo.GetConcept(t.Context(), c.BundleID, cp)
	require.NoError(t, err, "the concept is live, not in the trash")
	assert.Equal(t, okf.AssetType, concept.Type)
	after, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, after.Listing, "the replacement's number stands")
	assert.Len(t, connectionSyncRows(t, f), before, "the stale pass wrote no row")
}

// A rival's live change names an absent file between the pass's selection and its gone-write: the change's write
// marks the row with the listing's number, the store refuses the gone-write (ErrAssetNamed), and the pass goes past
// the file — the turn does not end, the file stands as the change wrote it and its concept is live; the provider's
// page is read, and a pass that changed nothing writes no row.
func TestConnectionPassGoesPastAnAbsentAChangeNamedUnderTheListing(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("c")}, source.WrapListing("c3", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
		func() ([]source.Change, string, error) { return nil, "log-1", nil },
	}
	row := rivalTurns(t, f, c, 3)
	relister, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, relister.Gone)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	require.Equal(t, 2, row.Listing)
	before := len(connectionSyncRows(t, f))
	b, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)

	// The rival's pass writes c's live change — another hash, another modified time — under the listing the stale
	// pass saw: the changed lane, a fresh version, the row pending.
	named := false
	between := &landedBetween{Store: f.repo, after: func() {
		named = true
		change := rivalFile("c")
		change.Hash, change.ModifiedAt = "h-c-again", time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
		skipped, err := f.svc.applyChange(t.Context(), f.repo, b, row, &change, &ConnectionCounts{})
		require.NoError(t, err)
		require.False(t, skipped)
	}}
	counts, status, err := f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.True(t, named, "the pass selected an absent asset")
	assert.Equal(t, "", status, "the turn goes on: the listing did not move")
	assert.Equal(t, ConnectionCounts{}, counts, "nothing is gone; the provider's page changed nothing")
	a, cp, v := f.asset(t, c.ID, "id:c")
	assert.Equal(t, store.AssetPending, a.State, "the file stands as the change wrote it")
	assert.Equal(t, "h-c-again", a.SourceHash)
	assert.Equal(t, 2, v, "written once by the change: gone-writes and the trash landed none")
	_, err = f.repo.GetConcept(t.Context(), b.ID, cp)
	require.NoError(t, err, "the concept is live, not in the trash")
	absent, err := f.repo.ConnectionAbsent(t.Context(), c.ID, 2, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, absent, "the file is named under the listing: not absent")
	after, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, "log-1", after.Cursor, "the provider's page was read past the file")
	assert.Len(t, connectionSyncRows(t, f), before, "a pass that changed nothing wrote no row")
	rival.seen = 5
	counts, status, err = f.svc.passConnection(t.Context(), f.repo, after)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts, "nothing is absent: the reconciliation ends with none taken")
	after, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, after.Listing, "the number is cleared")
}

// A listing the source begins again inside the call — the provider no longer knew the listing's cursor — is
// another listing: its page is a first one, the store gives it another number, and the files the listing left
// behind, marked with the old one, are absent under the new — taken away as its last page lands, not kept for
// good. The turn's row says relisted.
func TestConnectionPassTakesAListingBegunAgainInsideTheCallForAnother(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, false), nil
		},
		// The provider forgot c2: the source lists the folder again, and answers the page one it got.
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	require.Equal(t, 1, row.Listing, "the listing's number stands while its pages are read")
	_, _, _, readingListing := source.UnwrapListing(row.Cursor)
	require.True(t, readingListing, "the cursor the pass holds is the listing's")

	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Gone: 1}, counts, "a is named again and stands; b, which the listing left behind named, is gone")
	a, _, _ := f.asset(t, c.ID, "id:a")
	assert.Equal(t, store.AssetPending, a.State)
	b, _, _ := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetGone, b.State, "a file of the listing left behind is not kept for good")
	after, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, after.Listing, "the other listing is whole: none is absent under its number")
	rows := connectionSyncRows(t, f)
	require.Len(t, rows, 3, "the two pages' rows, and the turn's that begins and ends the other listing")
	assert.Equal(t, true, rows[2]["relisted"], "the turn's row says relisted")
	assert.Equal(t, float64(1), rows[2]["gone"])
	assert.NotContains(t, rows[1], "relisted", "the pages of the listing left behind said nothing of it")
}

// An absent asset whose row went gone and whose concept stayed live — the write landed and the trash after it
// did not — is asked again: the next listing that does not name it finishes the deletion, the concept trashed
// under the version read then, and counted gone. Before, the absent query passed a gone row by, and the concept
// stood live for good.
func TestConnectionPassFinishesADeletionWhoseTrashDidNotLand(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c8", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, counts.Gone, "the relist does not name b: it is gone")
	b, pb, version := f.asset(t, c.ID, "id:b")
	require.Equal(t, store.AssetGone, b.State)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	require.Zero(t, row.Listing, "the listing is whole")
	f.now = row.NextPassAt.Add(time.Second)

	// The state a failure between the two writes leaves: the row gone, the concept live.
	_, err = f.svc.RestoreConcept(t.Context(), f.tok, f.slug, pb)
	require.NoError(t, err)
	live, _, liveVersion, err := f.repo.AssetByExternal(t.Context(), c.ID, "id:b")
	require.NoError(t, err)
	require.Equal(t, store.AssetGone, live.State)
	require.NotEqual(t, version, liveVersion, "the concept stands live again, at another version")

	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Gone: 1}, counts, "a is named again; b's deletion is finished")
	_, err = f.repo.GetConcept(t.Context(), c.BundleID, pb)
	require.ErrorIs(t, err, store.ErrNotFound, "the concept is in the trash")
	after, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Zero(t, after.Listing, "the listing is whole: none is absent")
}

// absentAsks is the store of a pass that records the id each page of the absent was asked past.
type absentAsks struct {
	store.Store
	after []int64
}

func (s *absentAsks) ConnectionAbsent(ctx context.Context, id int64, listing int, after int64, limit int) ([]store.AbsentAsset, error) {
	s.after = append(s.after, after)
	return s.Store.ConnectionAbsent(ctx, id, listing, after, limit)
}

// Sixteen absent a lease of another token refuses, and one eligible behind them, a page of one: a turn asks its
// sixteen pages and ends by its bound with the last id it looked at on the row — the next turn asks past it and
// takes the eligible one; the turn after reaches the end and hands the head back, and the refused come round again.
func TestConnectionPassTakesTheAbsentPastSixteenRefused(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	const named = 17
	pages := []func() ([]source.Change, string, error){}
	for i := 1; i <= named; i++ {
		id := fmt.Sprintf("f%02d", i)
		pages = append(pages, func() ([]source.Change, string, error) {
			return []source.Change{rivalFile(id)}, source.WrapListing("c"+id, i == 1, i == named), nil
		})
	}
	pages = append(pages,
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("f18")}, source.WrapListing("c9", true, true), nil
		},
		func() ([]source.Change, string, error) { return nil, "log-1", nil },
	)
	rival.pages = pages
	row := rivalTurns(t, f, c, named)

	// The relist names one file: the seventeen it does not name are absent, by their id; the first sixteen are
	// Tasks another token holds.
	refuse := func(ext string) {
		t.Helper()
		_, p, _ := f.asset(t, c.ID, ext)
		_, _, err := f.svc.PutConcept(t.Context(), f.tok, f.slug, p, "---\ntype: Task\ntitle: t\nstatus: open\n---\nwork\n")
		require.NoError(t, err)
		concept, err := f.repo.GetConcept(t.Context(), c.BundleID, p)
		require.NoError(t, err)
		_, ok, err := f.repo.ClaimTaskRowBy(t.Context(), concept.ID, "another-token", store.Claimant{Holder: "another", Session: "session-1"}, time.Hour)
		require.NoError(t, err)
		require.True(t, ok)
	}
	last, eligible := "f16", "f17"
	for i := 1; i <= 16; i++ {
		refuse(fmt.Sprintf("id:f%02d", i))
	}
	sixteenth, _, _ := f.asset(t, c.ID, "id:"+last)
	seventeenth, _, _ := f.asset(t, c.ID, "id:"+eligible)
	asked := &absentAsks{Store: f.repo}
	turn := func(asks int, from int64) ConnectionCounts {
		t.Helper()
		asked.after = nil
		counts, status, err := f.svc.passConnection(t.Context(), asked, row)
		require.NoError(t, err)
		require.Equal(t, "", status)
		require.Len(t, asked.after, asks, "the pages of the absent the turn asked")
		assert.Equal(t, from, asked.after[0], "the id the first page was asked past")
		row, err = f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		f.now = row.NextPassAt.Add(time.Second)
		return counts
	}

	counts := turn(reconcileAsks, 0)
	assert.Zero(t, counts.Gone, "sixteen refused: the turn ends by its bound")
	assert.Equal(t, 2, row.Listing)
	assert.Equal(t, sixteenth.ID, row.After, "the row keeps the id of the last asset the turn looked at")

	counts = turn(1, sixteenth.ID)
	assert.Equal(t, 1, counts.Gone, "the next turn asks past the refused and takes the eligible one")
	a, _, _ := f.asset(t, c.ID, "id:"+eligible)
	assert.Equal(t, store.AssetGone, a.State)
	assert.Equal(t, seventeenth.ID, row.After)

	turn(1, seventeenth.ID)
	assert.Equal(t, 2, row.Listing, "the refused keep the number standing")
	assert.Zero(t, row.After, "the turn reached the end: the next starts from the head")

	counts = turn(reconcileAsks, 0)
	assert.Zero(t, counts.Gone)
	assert.Equal(t, sixteenth.ID, row.After, "the refused were asked again, and the turn ended by its bound")
	a, _, _ = f.asset(t, c.ID, "id:f01")
	assert.Equal(t, store.AssetPending, a.State, "the refused absent is left as it stands")
}

// rereadBetween is the store of a pass whose reread of a gone asset — the row gone, its concept live — is
// followed by a rival's live change of the file before the pass's trash.
type rereadBetween struct {
	store.Store
	ext  string
	live func()
	done bool
}

func (s *rereadBetween) AssetByExternal(ctx context.Context, connID int64, ext string) (a *store.Asset, p string, v int, err error) {
	a, p, v, err = s.Store.AssetByExternal(ctx, connID, ext)
	if err == nil && ext == s.ext && a.State == store.AssetGone && !s.done {
		s.done = true
		s.live()
	}
	return a, p, v, err
}

// The state a failure between the two writes leaves — the row gone, the concept live — and a live change of the
// file between the pass's reread and its trash: the change's write grows the concept's version and marks the row
// under the standing listing, and the trash under the version the reread answered is refused as a version met —
// the concept stays live, and the file is not absent. The version is the trash's guard where a write landed; a
// mark no write carries is the next test's.
func TestConnectionPassLeavesAFileALiveChangeWroteBetweenTheRereadAndTheTrash(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c8", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, counts.Gone)
	gone, pb, _ := f.asset(t, c.ID, "id:b")
	require.Equal(t, store.AssetGone, gone.State)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)

	// The row gone, the concept live; the listing that stands names a alone, so b is asked as absent.
	_, err = f.svc.RestoreConcept(t.Context(), f.tok, f.slug, pb)
	require.NoError(t, err)
	_, _, restored, err := f.repo.AssetByExternal(t.Context(), c.ID, "id:b")
	require.NoError(t, err)
	bundle, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)
	named := false
	between := &rereadBetween{Store: f.repo, ext: "id:b", live: func() {
		named = true
		standing, err := f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		change := rivalFile("b")
		change.Hash = "h-b-again"
		skipped, err := f.svc.applyChange(t.Context(), f.repo, bundle, standing, &change, &ConnectionCounts{})
		require.NoError(t, err)
		require.False(t, skipped)
	}}
	counts, status, err = f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.True(t, named, "the pass reread the gone asset")
	assert.Equal(t, "", status)
	assert.Zero(t, counts.Gone, "the trash under the version the reread answered was refused")
	a, cp, v := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetPending, a.State, "the file stands as the change wrote it")
	assert.Equal(t, "h-b-again", a.SourceHash)
	assert.Equal(t, restored+1, v, "written once by the change: the trash landed nothing")
	_, err = f.repo.GetConcept(t.Context(), bundle.ID, cp)
	require.NoError(t, err, "the concept is live, not in the trash")
	standing, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	absent, err := f.repo.ConnectionAbsent(t.Context(), c.ID, standing.Listing, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, absent, "the row is marked under the standing listing: the file is not absent")
}

// The state a failure between the two writes leaves — the row gone, the concept live — and a page of the standing
// listing landing its mark on the file between the pass's reread and its trash: the mark is a change the hash rule
// skipped, so no write grew the version. The trash is held to the listing as the gone-write was — the store reads
// the mark (ErrAssetNamed) and trashes nothing — and the listing names the file: the pass writes it back in the
// turn, as a page's change does. The row is pending, the concept live with the live body, counted updated, never
// gone, and the file is not absent. Before, the row stood gone under the gone body until a change named the file.
func TestConnectionPassLeavesAFileAPageMarkedBetweenTheRereadAndTheTrash(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c8", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, counts.Gone)
	gone, pb, _ := f.asset(t, c.ID, "id:b")
	require.Equal(t, store.AssetGone, gone.State)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)

	// The row gone, the concept live; the listing that stands names a alone, so b is asked as absent.
	_, err = f.svc.RestoreConcept(t.Context(), f.tok, f.slug, pb)
	require.NoError(t, err)
	_, _, restored, err := f.repo.AssetByExternal(t.Context(), c.ID, "id:b")
	require.NoError(t, err)
	bundle, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)
	named := false
	between := &rereadBetween{Store: f.repo, ext: "id:b", live: func() {
		named = true
		standing, err := f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		landed, err := f.repo.ConnectionSynced(t.Context(), c.ID, standing.Cursor, "c-page", standing.NextPassAt, nil,
			&store.ListingPage{IDs: []string{"id:b"}})
		require.NoError(t, err)
		require.True(t, landed, "the page landed its mark")
	}}
	counts, status, err = f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.True(t, named, "the pass reread the gone asset")
	assert.Equal(t, "", status)
	assert.Zero(t, counts.Gone, "the trash held to the listing was refused: the page named the file")
	assert.Equal(t, 1, counts.Updated, "and the file was written back in the turn")
	a, cp, v := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetPending, a.State, "the row is pending again")
	assert.Equal(t, restored+1, v, "the live body written once over the gone one")
	concept, err := f.repo.GetConcept(t.Context(), bundle.ID, cp)
	require.NoError(t, err, "the concept is live, not in the trash")
	assert.Contains(t, concept.Content, "The file b.txt", "the live body, not the gone one")
	standing, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	absent, err := f.repo.ConnectionAbsent(t.Context(), c.ID, standing.Listing, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, absent, "the row is marked under the standing listing: the file is not absent")
}

// takenBefore is the store of a pass whose read of a pending asset — by its external id — is answered after a rival's
// deletion of it landed whole: the gone-write and the trash.
type takenBefore struct {
	store.Store
	ext   string
	rival func(a *store.Asset, p string, v int)
	done  bool
}

func (s *takenBefore) AssetByExternal(ctx context.Context, connID int64, ext string) (a *store.Asset, p string, v int, err error) {
	a, p, v, err = s.Store.AssetByExternal(ctx, connID, ext)
	if err == nil && ext == s.ext && a.State == store.AssetPending && !s.done {
		s.done = true
		s.rival(a, p, v)
	}
	return a, p, v, err
}

// Two replicas on one deletion: the pass reads the file pending, and a rival's deletion — the gone-write and the
// trash — lands before the answer reaches it. The pass's gone-write meets the concept in the trash with the gone body
// already, and answers as a write that changes nothing — never brought back to be put away again; the trash after it
// finds it gone. The turn ends as one that changed nothing: no error, no status, the version the rival's deletion
// gave, and no put row after the delete's.
func TestConnectionPassGoesPastADeletionAnotherReplicaLandedWhole(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{{ExternalID: "id:b", Deleted: true}}, "c9", nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	_, pb, before := f.asset(t, c.ID, "id:b")
	bundle, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)
	kinds := func() map[string]int {
		page, _, err := f.repo.Changes(t.Context(), 0, 200, nil)
		require.NoError(t, err)
		counted := map[string]int{}
		for _, ch := range page {
			if ch.Path == pb {
				counted[ch.Kind]++
			}
		}
		return counted
	}
	var was map[string]int
	taken := false
	beforeStore := &takenBefore{Store: f.repo, ext: "id:b", rival: func(a *store.Asset, p string, v int) {
		taken = true
		require.Equal(t, before, v, "the pass's read is the pending one, at the version before the deletion")
		standing, err := f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		require.NoError(t, f.svc.assetGone(t.Context(), f.repo, bundle, standing, a, p, 0))
		_, _, version, err := f.repo.AssetByExternal(t.Context(), c.ID, "id:b")
		require.NoError(t, err)
		require.Equal(t, before+1, version, "the rival's deletion landed whole")
		was = kinds() // the feed as the rival's two rows left it
	}}

	// The provider's page says the file is gone; the pass reads it pending, and the rival deletes it first.
	counts, status, err := f.svc.passConnection(t.Context(), beforeStore, row)
	require.NoError(t, err)
	require.True(t, taken, "the pass read the file pending before the rival's deletion")
	assert.Equal(t, "", status)
	assert.Zero(t, counts.Gone, "the deletion is the rival's: uncounted")
	a, _, v := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetGone, a.State)
	assert.Equal(t, before+1, v, "the version the rival's deletion gave: the pass wrote nothing")
	_, err = f.repo.GetConcept(t.Context(), bundle.ID, pb)
	require.ErrorIs(t, err, store.ErrNotFound, "the concept stays in the trash")
	now := kinds()
	assert.Equal(t, was[store.ActionConceptDelete], now[store.ActionConceptDelete], "one delete: no put away again")
	assert.Equal(t, was[store.ActionAssetUpsert], now[store.ActionAssetUpsert], "no put row after the delete's")
}

// The same two replicas on one selection: the listing's last page landed, the number stands and the file is absent;
// the pass reads it pending for its gone-write, and a rival's deletion lands whole before the answer reaches it. The
// gone-write answers unchanged over the concept in the trash, the pass goes on uncounted, and the turn is not the
// pass's end — where before the loser's error ended it, and ConnectionPass stopped for the database.
func TestConnectionPassReconcilesPastADeletionAnotherReplicaLandedWhole(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	_, pb, before := f.asset(t, c.ID, "id:b")
	bundle, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)
	taken := false
	beforeStore := &takenBefore{Store: f.repo, ext: "id:b", rival: func(a *store.Asset, p string, v int) {
		taken = true
		require.Equal(t, before, v, "the pass's read is the pending one, at the version before the deletion")
		standing, err := f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		require.NoError(t, f.svc.assetGone(t.Context(), f.repo, bundle, standing, a, p, standing.Listing))
		_, _, version, err := f.repo.AssetByExternal(t.Context(), c.ID, "id:b")
		require.NoError(t, err)
		require.Equal(t, before+1, version, "the rival's deletion landed whole")
	}}

	// The relist's one page names a alone; b is absent, and the rival deletes it before the pass's gone-write.
	counts, status, err := f.svc.passConnection(t.Context(), beforeStore, row)
	require.NoError(t, err)
	require.True(t, taken, "the pass read the absent file pending before the rival's deletion")
	assert.Equal(t, "", status)
	assert.Zero(t, counts.Gone, "the deletion is the rival's: uncounted")
	a, _, v := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetGone, a.State)
	assert.Equal(t, before+1, v, "the version the rival's deletion gave: the pass wrote nothing")
	_, err = f.repo.GetConcept(t.Context(), bundle.ID, pb)
	require.ErrorIs(t, err, store.ErrNotFound, "the concept stays in the trash")
	standing, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Zero(t, standing.Listing, "nothing is absent: the number is cleared, and the next turn reads the provider")
}
