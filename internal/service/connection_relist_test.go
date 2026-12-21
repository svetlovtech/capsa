package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
)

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
			return []source.Change{rivalFile("a"), rivalFile("b")}, source.WrapListing("c1", false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("c"), rivalFile("d")}, source.WrapListing("c2", true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true), nil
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
