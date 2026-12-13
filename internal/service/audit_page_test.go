package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// auditStamp is the clock of the audit rows a test writes by hand: a row a second, as a log writes under a still clock.
var auditStamp = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func auditRow(id int64, seconds int) store.AuditEntry {
	return store.AuditEntry{ID: id, Action: "concept.put", CreatedAt: auditStamp.Add(time.Duration(seconds) * time.Second)}
}

// An audit page is written in the shape of its log. Over one log as it always was — the first page with next and
// without has_more, a page after a cursor with next and has_more —, byte for byte; over several logs with its
// position in next_cursor, and next — the number of no one log — not written.
func TestAnAuditPageIsWrittenInTheShapeOfItsLog(t *testing.T) {
	rows := []store.AuditEntry{{
		ID: 3, Actor: "admin:admin", Action: "concept.put", Path: "notes/one",
		Detail: json.RawMessage(`{"version":2}`), CreatedAt: auditStamp,
	}}
	kept := `{"audit":[{"id":3,"actor":"admin:admin","action":"concept.put","path":"notes/one","detail":{"version":2},"created_at":"2026-12-13T12:00:00Z"}]`

	first, err := json.Marshal(&AuditPage{Audit: rows, Next: 3, newest: true})
	require.NoError(t, err)
	assert.Equal(t, kept+`,"next":3}`, string(first), "the first page, as it always was")

	empty, err := json.Marshal(&AuditPage{Audit: rows, Next: 3})
	require.NoError(t, err)
	assert.Equal(t, kept+`,"next":3,"has_more":false}`, string(empty), "a page after a cursor, as it always was")

	more, err := json.Marshal(&AuditPage{Audit: rows, HasMore: true})
	require.NoError(t, err)
	assert.Equal(t, kept+`,"next":0,"has_more":true}`, string(more), "an empty page stays at its cursor, as it always did")

	none, err := json.Marshal(&AuditPage{Audit: []store.AuditEntry{}})
	require.NoError(t, err)
	assert.Equal(t, `{"audit":[],"next":0,"has_more":false}`, string(none))

	over, err := json.Marshal(&AuditPage{Audit: rows, HasMore: true, NextCursor: "a-position"})
	require.NoError(t, err)
	assert.Equal(t, kept+`,"next_cursor":"a-position","has_more":true}`, string(over), "over several logs the position leaves in next_cursor")
}

// The audit rows go through the feed's merge: a log far behind — its rows stamped before the others' — comes first
// whatever its numbers, a page is cut once, each log's entry moves to its last row shown, and the page after the
// position shows the rest once: none missed between two pages and none repeated.
func TestTheAuditRowsGoThroughTheFeedsMerge(t *testing.T) {
	lists := []logRows[store.AuditEntry]{
		{log: "", rows: []store.AuditEntry{auditRow(5, 100), auditRow(6, 101), auditRow(7, 102)}},
		{log: "a", rows: []store.AuditEntry{auditRow(9, 200), auditRow(10, 201)}},
		{log: "b", rows: []store.AuditEntry{auditRow(1, 0), auditRow(2, 1), auditRow(3, 2), auditRow(4, 3)}},
	}
	pos := FeedPosition{}
	shown, hasMore := feedAudit.cut(lists, 5)
	assert.True(t, hasMore)
	first := make([]int64, 0, len(shown))
	for _, r := range shown {
		first = append(first, lists[r.list].rows[r.row].ID)
	}
	assert.Equal(t, []int64{1, 2, 3, 4, 5}, first, "the log far behind first, then the home's")
	feedAudit.advance(&pos, lists, shown)
	assert.Equal(t, int64(4), pos.after("b"))
	assert.Equal(t, int64(5), pos.after(""))
	assert.Equal(t, int64(0), pos.after("a"), "a log whose rows were all cut keeps its entry")

	rest := []logRows[store.AuditEntry]{
		{log: "", rows: lists[0].rows[1:]},
		{log: "a", rows: lists[1].rows},
	}
	shown, hasMore = feedAudit.cut(rest, 5)
	assert.False(t, hasMore)
	second := make([]int64, 0, len(shown))
	for _, r := range shown {
		second = append(second, rest[r.list].rows[r.row].ID)
	}
	assert.Equal(t, []int64{6, 7, 9, 10}, second, "the rest once")
	feedAudit.advance(&pos, rest, shown)
	assert.Equal(t, int64(7), pos.after(""))
	assert.Equal(t, int64(10), pos.after("a"))
}
