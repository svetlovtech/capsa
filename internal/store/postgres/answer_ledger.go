package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The ledger of the answers' bytes. Every call writes a row of the journal, and no read of the ledger may walk the
// journal: the sums are kept in the ledger instead — a row a day, a tool, a token's id and the slug the call named —
// and a watermark, the seq of the last row a fold took. The fold is the query log's: a page of rows after the
// watermark goes into the ledger in one transaction, the watermark moved by a compare-and-set, so a page sent
// again — or sent by two callers at once — lands once. The retention deletes the folded rows alone: a tool's row is
// never deleted before a fold has counted it, and a journal never folded keeps every row a tool wrote; a route's row
// is no fold's, and its age alone deletes it. The day is the row's, in UTC.

// journalLedgerCounter is the name of the fold's watermark among the counters.
const journalLedgerCounter = "journal:"

// callRow is what a fold reads of a row of the journal.
type callRow struct {
	seq                   int64
	at                    time.Time
	ms                    int
	tool, tokenID, bundle string
	bytes                 int64
}

// written is when the row was made: the call's end — the row is written as the call answers — and the grace is
// counted from it, never from the call's start. A call longer than the grace would else be foldable before its row
// committed, and a fold that took a row sequenced after it would pass it by for good.
func (r callRow) written() time.Time {
	return r.at.Add(time.Duration(r.ms) * time.Millisecond)
}

// ledgerWatermark reads the fold's watermark: the seq of the last row a fold took, and whether a fold ever landed.
func ledgerWatermark(ctx context.Context, tx *sql.Tx) (seq int64, value float64, folded bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT value FROM counters WHERE name = $1`, journalLedgerCounter).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, mapErr(err)
	}
	return int64(value), value, true, nil
}

// ledgerPage reads the page a fold takes: the rows a tool wrote after the watermark, the oldest first, at most
// limit, and keeps what one fold may take of them — the rows up to the first written less than the grace ago. A
// route's row is never a fold's: it carries no bytes, and the page passes it by.
func ledgerPage(ctx context.Context, tx *sql.Tx, limit int, wm int64, folded bool, now time.Time) ([]callRow, error) {
	q := `SELECT seq, at, ms, name, token_id, COALESCE(bundle, ''), bytes FROM journal WHERE kind = 'tool'`
	var args []any
	if folded {
		q += ` AND seq > $1`
		args = append(args, wm)
	}
	args = append(args, limit)
	rows, err := tx.QueryContext(ctx, q+fmt.Sprintf(` ORDER BY seq LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var page []callRow
	for rows.Next() {
		var r callRow
		if err := rows.Scan(&r.seq, &r.at, &r.ms, &r.tool, &r.tokenID, &r.bundle, &r.bytes); err != nil {
			return nil, mapErr(err)
		}
		r.at = utc(r.at)
		page = append(page, r)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	n := 0
	cutoff, n := now.Add(-foldGrace), 0
	for n < len(page) && !page[n].written().After(cutoff) {
		n++
	}
	return page[:n], nil
}

// FoldJournal sums at most limit rows of the journal into the ledger and answers how many it took. One transaction:
// the page, the watermark moved by a compare-and-set, the ledger grown. The watermark moves only from the value the
// page was read after, so a refused repeat answers 0 and no error, and nothing of it is written. An empty page
// writes nothing. now is the caller's clock; ahead of the server's it only delays the fold, never loses a row. The
// grace is counted from when a row was written (callRow.written), and a write commits within its own timeout.
func (s *Store) FoldJournal(ctx context.Context, limit int, now time.Time) (int, error) { //nolint:dupl // the query log's fold's shape by design: a page, the watermark by a compare-and-set, the growth — over the journal and its own ledger, with the grace of their own
	if limit <= 0 {
		return 0, nil
	}
	var took int
	err := s.transact(ctx, func(tx *sql.Tx) error {
		wm, expected, folded, err := ledgerWatermark(ctx, tx)
		if err != nil {
			return err
		}
		page, err := ledgerPage(ctx, tx, limit, wm, folded, now)
		if err != nil || len(page) == 0 {
			return err
		}
		last := page[len(page)-1]
		moved, err := tx.ExecContext(ctx, `INSERT INTO counters (name, value, last_at) VALUES ($1, $2, $3)
			ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value, last_at = EXCLUDED.last_at
			WHERE counters.value = $4`, journalLedgerCounter, float64(last.seq), last.at, expected)
		if err != nil {
			return mapErr(err)
		}
		n, err := moved.RowsAffected()
		if err != nil {
			return mapErr(err)
		}
		if n == 0 {
			return nil
		}
		if err := growAnswerLedger(ctx, tx, page); err != nil {
			return err
		}
		took = len(page)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("the journal's fold: %w", err)
	}
	return took, nil
}

// ledgerKey is a row of the ledger: the day, the tool, the token and the bundle a page's rows are summed under.
type ledgerKey struct {
	day           time.Time
	tool, tokenID string
	bundle        string
}

// growAnswerLedger adds one page up into the ledger, in one statement: a row is grown where it stands and made with
// the page's sums where it does not. The day is the row's, in UTC; the arrays are in the order the page met the keys.
func growAnswerLedger(ctx context.Context, tx *sql.Tx, page []callRow) error {
	type sum struct {
		calls, bytes int64
	}
	var keys []ledgerKey
	byKey := map[ledgerKey]*sum{}
	for _, r := range page {
		k := ledgerKey{day: r.at.UTC().Truncate(24 * time.Hour), tool: r.tool, tokenID: r.tokenID, bundle: r.bundle}
		s := byKey[k]
		if s == nil {
			s = &sum{}
			byKey[k] = s
			keys = append(keys, k)
		}
		s.calls++
		s.bytes += r.bytes
	}
	days := make([]time.Time, len(keys))
	tools := make([]string, len(keys))
	tokens := make([]string, len(keys))
	bundles := make([]string, len(keys))
	calls := make([]int64, len(keys))
	bytes := make([]int64, len(keys))
	for i, k := range keys {
		days[i], tools[i], tokens[i], bundles[i] = k.day, k.tool, k.tokenID, k.bundle
		calls[i], bytes[i] = byKey[k].calls, byKey[k].bytes
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO answer_ledger (day, tool, token_id, bundle, calls, bytes)
		SELECT * FROM unnest($1::date[], $2::text[], $3::text[], $4::text[], $5::bigint[], $6::bigint[])
			AS page(day, tool, token_id, bundle, calls, bytes)
		ON CONFLICT (day, tool, token_id, bundle) DO UPDATE SET
			calls = answer_ledger.calls + EXCLUDED.calls,
			bytes = answer_ledger.bytes + EXCLUDED.bytes`,
		days, tools, tokens, bundles, calls, bytes)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

// answerLedgerSQL reads the ledger and the journal's unfolded rows in one statement, so the two are one snapshot:
// the tail is every row a tool wrote after the watermark, summed as the fold sums a page; the ledger's rows are the
// days asked. The two are summed by the key — a row of the ledger and a row of the tail under one key, as a fold
// that took a page of the key's rows leaves — so a key answers one row. The first day is since's in UTC, whatever
// the session's zone: a timestamptz cast to a date is cut at the session's midnight. A token and a bundle narrow
// both, an empty one narrowing nothing.
const answerLedgerSQL = `SELECT day, tool, token_id, bundle, sum(calls)::bigint AS calls, sum(bytes)::bigint AS bytes FROM (
	SELECT day, tool, token_id, bundle, calls, bytes FROM answer_ledger
	WHERE day >= ($2::timestamptz AT TIME ZONE 'UTC')::date AND ($3::text = '' OR token_id = $3) AND ($4::text = '' OR bundle = $4)
	UNION ALL
	SELECT day, tool, token_id, bundle, calls, bytes FROM (
		SELECT (at AT TIME ZONE 'UTC')::date AS day, name AS tool, token_id, COALESCE(bundle, '') AS bundle,
			count(*)::bigint AS calls, sum(bytes)::bigint AS bytes
		FROM journal
		WHERE seq > COALESCE((SELECT value::bigint FROM counters WHERE name = $1), 0) AND kind = 'tool' AND at >= $2
			AND ($3::text = '' OR token_id = $3) AND ($4::text = '' OR COALESCE(bundle, '') = $4)
		GROUP BY 1, 2, 3, 4
	) AS tail
) AS rows GROUP BY day, tool, token_id, bundle`

// AnswerLedger is the ledger of the answers' bytes for the days from since — a row a day, a tool, a token and a
// bundle: the calls and their encoded bytes, the journal's unfolded rows summed with the ledger's own. Narrowed to
// one token and one bundle when they are named. Ordered by the day, the tool, the token and the bundle. A journal
// that wrote nothing in the window is an empty list.
func (s *Store) AnswerLedger(ctx context.Context, since time.Time, tokenID, bundle string) ([]store.AnswerRow, error) {
	rows, err := s.db.QueryContext(ctx, answerLedgerSQL, journalLedgerCounter, since.UTC(), tokenID, bundle)
	if err != nil {
		return nil, fmt.Errorf("answer ledger: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.AnswerRow{}
	for rows.Next() {
		var (
			r   store.AnswerRow
			day time.Time
		)
		if err := rows.Scan(&day, &r.Tool, &r.TokenID, &r.Bundle, &r.Calls, &r.Bytes); err != nil {
			return nil, fmt.Errorf("answer ledger: %w", mapErr(err))
		}
		r.Day = utc(day)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("answer ledger: %w", mapErr(err))
	}
	slices.SortFunc(out, func(a, b store.AnswerRow) int {
		if c := a.Day.Compare(b.Day); c != 0 {
			return c
		}
		return strings.Compare(a.Tool+"\x00"+a.TokenID+"\x00"+a.Bundle, b.Tool+"\x00"+b.TokenID+"\x00"+b.Bundle)
	})
	return out, nil
}
