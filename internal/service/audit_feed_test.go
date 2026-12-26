package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// auditKey names an audit row across two logs: its number, its action, its path and its stamp.
func auditKey(e *store.AuditEntry) string {
	return fmt.Sprintf("%d|%s|%s|%s", e.ID, e.Action, e.Path, e.CreatedAt.Format(time.RFC3339Nano))
}

// auditPaths are a page's rows by their path, in the page's order.
func auditPaths(rows []store.AuditEntry) []string {
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].Path)
	}
	return out
}

// everyAuditRow is every row of the home's log and of the base's own, by auditKey: what a page over the two logs
// shows, each once.
func everyAuditRow(t *testing.T, home, own store.Store) map[string]store.AuditEntry {
	t.Helper()
	ctx := t.Context()
	out := map[string]store.AuditEntry{}
	for _, st := range []store.Store{home, own} {
		rows, err := st.AuditAfter(ctx, 0, 1000)
		require.NoError(t, err)
		for _, row := range rows {
			out[auditKey(&row)] = row
		}
	}
	return out
}

// The administrator's log spans the logs as the feed does: with the setting on and a base outside the home, a page
// opened at 0 shows every row of the home's log and of the base's own once, in the order of their stamps, each with
// the detail its store wrote, and the page's position leaves in next_cursor. Before, the home's log alone answered.
func TestTheAuditLogOverSeveralLogsShowsEveryRowOnceWithItsDetail(t *testing.T) {
	svc, home, _, own, _ := twoLogs(t)
	ctx := t.Context()
	ownStore, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	every := everyAuditRow(t, home, ownStore)
	require.Greater(t, len(every), 8, "rows in both logs")

	from := int64(0)
	page, err := svc.AuditCursor(ctx, &from, "", 0)
	require.NoError(t, err)
	require.Len(t, page.Audit, len(every), "every row of both logs")
	seen := map[string]bool{}
	for _, row := range page.Audit {
		key := auditKey(&row)
		assert.False(t, seen[key], "a row once: %s", key)
		seen[key] = true
		kept, ok := every[key]
		require.True(t, ok, "a row of one of the two logs: %s", key)
		assert.Equal(t, string(kept.Detail), string(row.Detail), "the detail whole, as its store wrote it")
		assert.Equal(t, kept.Actor, row.Actor)
	}
	assert.Len(t, seen, len(every), "every row once")
	assert.True(t, slices.IsSortedFunc(page.Audit, func(a, b store.AuditEntry) int { return a.CreatedAt.Compare(b.CreatedAt) }),
		"in the order of the stamps")
	assert.False(t, page.HasMore)
	assert.Zero(t, page.Next, "next is the number of no one log")
	require.NotEmpty(t, page.NextCursor, "over several logs the position leaves in next_cursor")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"next_cursor":`)
	assert.NotContains(t, string(raw), `"next":`)

	// The position: an entry a log at its last row shown.
	p, err := decodeFeedPosition(page.NextCursor)
	require.NoError(t, err)
	homeRows, err := home.AuditAfter(ctx, 0, 1000)
	require.NoError(t, err)
	ownRows, err := ownStore.AuditAfter(ctx, 0, 1000)
	require.NoError(t, err)
	assert.Equal(t, homeRows[len(homeRows)-1].ID, p.after(""), "the home's entry at its last row shown")
	assert.Equal(t, ownRows[len(ownRows)-1].ID, p.after(own.Database), "the base's entry at its last row shown")
}

// A page of the audit log over several logs is cut once from the logs' merged pages, and the pages that follow show
// the rest once: none missed between two pages and none repeated, at limits that cut either log's page, the detail
// whole in every page.
func TestAPageOfTheAuditLogOverSeveralLogsIsFollowedToItsEnd(t *testing.T) {
	svc, home, _, own, _ := twoLogs(t)
	ctx := t.Context()
	ownStore, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	every := everyAuditRow(t, home, ownStore)
	for _, limit := range []int{1, 2, 3, 5, 100} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			from, cursor, more := int64(0), "", true
			since := &from
			seen := map[string]int{}
			for pages := 0; more; pages++ {
				require.Less(t, pages, 100, "a page never comes again")
				page, err := svc.AuditCursor(ctx, since, cursor, limit)
				require.NoError(t, err)
				assert.LessOrEqual(t, len(page.Audit), limit)
				for _, row := range page.Audit {
					seen[auditKey(&row)]++
					kept, ok := every[auditKey(&row)]
					require.True(t, ok, "a row of one of the two logs")
					assert.Equal(t, string(kept.Detail), string(row.Detail), "the detail whole")
				}
				since, more, cursor = nil, page.HasMore, page.NextCursor
			}
			require.Len(t, seen, len(every), "every row of both logs")
			for key, n := range seen {
				assert.Equal(t, 1, n, "once: %s", key)
			}
		})
	}
}

// Over several logs a request with neither since nor cursor is the baseline at every head: the page is empty, its
// position an entry a log at its own head, and the page after it shows what is written in either log since. since
// beside cursor, a number that names no log and a cursor that does not decode are refused.
func TestTheAuditBaselineOverSeveralLogsIsAHeadALog(t *testing.T) {
	svc, home, _, own, _ := twoLogs(t)
	ctx := t.Context()
	ownStore, err := svc.storeOf(ctx, own)
	require.NoError(t, err)

	page, err := svc.AuditCursor(ctx, nil, "", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Audit)
	assert.False(t, page.HasMore)
	p, err := decodeFeedPosition(page.NextCursor)
	require.NoError(t, err)
	head, err := home.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, head, p.after(""), "the home's entry at its head")
	ownHead, err := ownStore.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, ownHead, p.after(own.Database), "the base's entry at its head")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"next_cursor":`)
	assert.NotContains(t, string(raw), `"next":`)

	rest, err := svc.AuditCursor(ctx, nil, page.NextCursor, 0)
	require.NoError(t, err)
	assert.Empty(t, rest.Audit, "nothing stands past the heads")
	assert.False(t, rest.HasMore)

	writeMore(t, svc)
	next, err := svc.AuditCursor(ctx, nil, page.NextCursor, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/three", "notes/five"}, auditPaths(next.Audit), "what was written in either log")
	assert.False(t, next.HasMore)

	zero := int64(0)
	_, err = svc.AuditCursor(ctx, &zero, page.NextCursor, 0)
	assert.ErrorIs(t, err, ErrFeedTwoCursors)
	bare := int64(7)
	_, err = svc.AuditCursor(ctx, &bare, "", 0)
	assert.ErrorIs(t, err, ErrFeedBareSince)
	_, err = svc.AuditCursor(ctx, nil, "not-a-position", 0)
	assert.ErrorIs(t, err, ErrBadFeedCursor)
}

// A database that cannot be opened is left out of the administrator's log, as out of the feed: the page shows the
// logs that open, has_more stands while the one left out waits, its entry stays where the position had it — not
// made, not moved —, and the page after the position shows its rows from the first when it opens.
func TestADatabaseLeftOutOfTheAuditLogKeepsItsEntryAndMakesMoreFollow(t *testing.T) {
	svc, home, dsn, own, _ := twoLogs(t)
	ctx := t.Context()
	ownStore, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	ownRows, err := ownStore.AuditAfter(ctx, 0, 1000)
	require.NoError(t, err)
	require.NoError(t, svc.CloseBaseStores())
	open, shut := teststore.BaseOpener(t, dsn), true
	gated := func(ctx context.Context, database string) (store.Store, error) {
		if shut && database == own.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	var lines bytes.Buffer
	dark := New(home, nil, slog.New(slog.NewTextHandler(&lines, nil)), Config{DatabasePerBase: true, OpenDatabase: gated})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })

	from := int64(0)
	page, err := dark.AuditCursor(ctx, &from, "", 0)
	require.NoError(t, err)
	homeRows, err := home.AuditAfter(ctx, 0, 1000)
	require.NoError(t, err)
	assert.Len(t, page.Audit, len(homeRows), "the home's rows alone")
	assert.True(t, page.HasMore, "a log waits")
	p, err := decodeFeedPosition(page.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, int64(0), p.after(own.Database), "the position knows no entry for the log left out")
	assert.Contains(t, lines.String(), "base=ops", "the database left out is named in the log, by its base")
	assert.NotContains(t, lines.String(), "dropped by hand", "and the server's words reach no log line")

	next, err := dark.AuditCursor(ctx, nil, page.NextCursor, 0)
	require.NoError(t, err)
	assert.Empty(t, next.Audit)
	assert.True(t, next.HasMore, "the page is never the last while a log is left out")

	// The database opens: the next page shows the base's rows from the first, and the log ends.
	shut = false
	rest, err := dark.AuditCursor(ctx, nil, next.NextCursor, 0)
	require.NoError(t, err)
	assert.Len(t, rest.Audit, len(ownRows), "the base's rows, none of the home's again")
	assert.False(t, rest.HasMore)
}
