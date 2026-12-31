package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// ledgerStore is the store as the ledger reads it: what each fold answers — a count, or a failure —, and the rows
// the ledger answers, with the window and the token they were asked with. A unit test's double: no server.
type ledgerStore struct {
	listingStore
	folds     []int
	foldErr   error
	foldsMade int
	limit     int
	rows      []store.AnswerRow
	since     time.Time
	tokenID   string
}

func (l *ledgerStore) FoldJournal(_ context.Context, limit int, _ time.Time) (int, error) {
	l.limit = limit
	i := l.foldsMade
	l.foldsMade++
	if l.foldErr != nil {
		return 0, l.foldErr
	}
	if i >= len(l.folds) {
		return 0, nil
	}
	return l.folds[i], nil
}

func (l *ledgerStore) AnswerLedger(_ context.Context, since time.Time, tokenID, _ string) ([]store.AnswerRow, error) {
	l.since, l.tokenID = since, tokenID
	return l.rows, nil
}

// The ledger of the answers' bytes by tool: the store's rows — a day, a tool, a token and a bundle — are summed by
// the tool over the day in UTC and over the seven days it ends; the fold runs first, a page while one comes back
// full, and its failure is not the read's.
func TestAnswerBytesSumsByToolOverTheDayAndTheWeek(t *testing.T) {
	now := time.Date(2026, 12, 31, 9, 5, 0, 0, time.UTC)
	today := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	restricted := &store.Token{ID: "tok-restricted", BundleIDs: []string{"b1"}}
	free := &store.Token{ID: "tok-free"}
	rows := []store.AnswerRow{
		{Day: today, Tool: "memory_search", TokenID: "tok-a", Bundle: "capsa", Calls: 3, Bytes: 900},
		{Day: today, Tool: "memory_search", TokenID: "tok-b", Bundle: "", Calls: 1, Bytes: 100},
		{Day: today.AddDate(0, 0, -2), Tool: "memory_search", TokenID: "tok-a", Bundle: "capsa", Calls: 10, Bytes: 5000},
		{Day: today.AddDate(0, 0, -1), Tool: "memory_get", TokenID: "tok-a", Bundle: "capsa", Calls: 2, Bytes: 20000},
		{Day: today.AddDate(0, 0, -7), Tool: "memory_get", TokenID: "tok-a", Bundle: "capsa", Calls: 9, Bytes: 90000},
	}
	tests := []struct {
		name  string
		folds []int
		tok   *store.Token
		want  []AnswerTool
		calls int
		since time.Time
		token string
	}{
		{
			name:  "the day is to-day in UTC alone, the week the seven days it ends, the greatest week first; no call to-day is a zero day",
			folds: []int{400},
			tok:   free,
			want: []AnswerTool{
				{Tool: "memory_get", Day: AnswerCount{0, 0}, Week: AnswerCount{11, 110000}},
				{Tool: "memory_search", Day: AnswerCount{4, 1000}, Week: AnswerCount{14, 6000}},
			},
			calls: 1,
		},
		{
			name:  "a restricted token reads its own calls alone, by its id",
			folds: []int{0},
			tok:   restricted,
			want: []AnswerTool{
				{Tool: "memory_get", Day: AnswerCount{0, 0}, Week: AnswerCount{11, 110000}},
				{Tool: "memory_search", Day: AnswerCount{4, 1000}, Week: AnswerCount{14, 6000}},
			},
			calls: 1,
			token: "tok-restricted",
		},
		{
			name:  "a full page is followed by the next, a short one ends the fold",
			folds: []int{store.JournalFoldPage, store.JournalFoldPage, 7},
			tok:   free,
			want: []AnswerTool{
				{Tool: "memory_get", Day: AnswerCount{0, 0}, Week: AnswerCount{11, 110000}},
				{Tool: "memory_search", Day: AnswerCount{4, 1000}, Week: AnswerCount{14, 6000}},
			},
			calls: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &ledgerStore{folds: tt.folds, rows: rows}
			svc := New(repo, nil, nil, Config{})
			got, err := svc.AnswerBytes(context.Background(), tt.tok, now)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.calls, repo.foldsMade, "the fold's calls")
			assert.Equal(t, store.JournalFoldPage, repo.limit, "a page is the store's")
			assert.Equal(t, today.AddDate(0, 0, -6), repo.since, "the window is the week's first midnight, in UTC")
			assert.Equal(t, tt.token, repo.tokenID)
		})
	}
}

// A fold that fails is not the read's: the rows that stayed unfolded are summed where they stand, and one line is
// logged — a count and an error, never a byte of content.
func TestAnswerBytesReadsOnWhenTheFoldFails(t *testing.T) {
	now := time.Date(2026, 12, 31, 9, 5, 0, 0, time.UTC)
	today := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	repo := &ledgerStore{foldErr: errors.New("the server closed the connection"),
		rows: []store.AnswerRow{{Day: today, Tool: "memory_search", Calls: 2, Bytes: 300}}}
	svc := New(repo, nil, nil, Config{})
	got, err := svc.AnswerBytes(context.Background(), nil, now)
	require.NoError(t, err)
	assert.Equal(t, []AnswerTool{{Tool: "memory_search", Day: AnswerCount{2, 300}, Week: AnswerCount{2, 300}}}, got)
	assert.Equal(t, 1, repo.foldsMade, "a failed fold is not sent again in the same read")
	assert.Empty(t, repo.tokenID, "no token is the installation's: every call")
}

// The day and the window are now's in UTC: a clock read eight hours west of UTC at 01:30 UTC is still the same UTC
// day, and the window's first midnight and the day's lines are the UTC ones.
func TestAnswerBytesTakesTheDayFromNowInUTC(t *testing.T) {
	utc := time.Date(2026, 12, 31, 1, 30, 0, 0, time.UTC)
	west := utc.In(time.FixedZone("PST", -8*60*60))
	today := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	rows := []store.AnswerRow{
		{Day: today, Tool: "memory_get", Calls: 2, Bytes: 300},
		{Day: today.AddDate(0, 0, -1), Tool: "memory_get", Calls: 5, Bytes: 500},
	}
	for _, now := range []time.Time{utc, west} {
		repo := &ledgerStore{rows: rows}
		svc := New(repo, nil, nil, Config{})
		got, err := svc.AnswerBytes(context.Background(), nil, now)
		require.NoError(t, err)
		assert.Equal(t, []AnswerTool{{Tool: "memory_get", Day: AnswerCount{2, 300}, Week: AnswerCount{7, 800}}}, got, now.String())
		assert.Equal(t, today.AddDate(0, 0, -6), repo.since, "the window is the week's first midnight, in UTC")
	}
}
