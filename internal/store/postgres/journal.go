package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A call is one row of the journal, each column its own: every column is what a page filters, orders or
// deletes by, and none holds content — the target is the key of a concept a call reads and the targets the
// keys of the documents a read of several answers, identifiers.

// journalColumns is what a page selects of a row, in scanJournal's order. A row that names no bundle, or reads
// no concept, answers an empty string for the one it lacks. The targets come as the text of a JSON list —
// array_to_json's, `[]` when the column is empty — for the driver answers an array as bytes.
const journalColumns = `seq, at, token_id, actor, kind, name, COALESCE(bundle, '') AS bundle, COALESCE(target, '') AS target, array_to_json(targets)::text AS targets, status, ms`

// journalPageSQL reads one page of the journal and the head — the newest number a row took — in one statement,
// so the two are one snapshot. cond is made of this file's constants; every value is a parameter. An empty page
// answers one row of NULLs beside the head: the page's columns come back empty, and seq comes back NULL,
// which is how journalRows tells that row from a call's.
const journalPageSQL = `SELECT p.seq, p.at, COALESCE(p.token_id, ''), COALESCE(p.actor, ''), COALESCE(p.kind, ''),
	COALESCE(p.name, ''), COALESCE(p.bundle, ''), COALESCE(p.target, ''), COALESCE(p.targets, '[]'), COALESCE(p.status, ''), COALESCE(p.ms, 0), h.value
FROM (SELECT COALESCE((SELECT seq FROM journal ORDER BY seq DESC LIMIT 1), 0) AS value) AS h
LEFT JOIN (
	SELECT ` + journalColumns + ` FROM journal WHERE `

// Journal writes one call: the row alone, in a statement of its own, with no counter and no audit row. The
// target and the targets are written as the row carries them — the targets an empty list where the row has
// none, the column's own rule — and the page is what makes a row with one key and no list answer a list of
// one. The send options change nothing: the statement is always awaited by a caller that bounded its wait.
func (s *Store) Journal(ctx context.Context, e store.JournalEntry, _ ...store.SendOption) error { //nolint:gocritic // the interface takes a row by value, as the usage's deltas are
	targets := slices.Clip(e.Targets)
	if targets == nil {
		targets = []string{} // an empty list, never a NULL: the column's own rule
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO journal (at, token_id, actor, kind, name, bundle, target, targets, status, ms)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $10::text[], $8, $9)`,
		e.At.UTC(), e.TokenID, e.Actor, e.Kind, e.Name, e.Bundle, e.Target, e.Status, e.Ms, targets); err != nil {
		return fmt.Errorf("journal: %w", mapErr(err))
	}
	return nil
}

// accountRowsSQL keeps the calls of one account: the rows whose token is a session of the user's or a token made
// for the account. A session is no row of the tokens, so the two are read apart.
const accountRowsSQL = `(token_id IN (SELECT id FROM sessions WHERE user_id = $%d)
	OR token_id IN (SELECT id FROM tokens WHERE user_id = $%d))`

// JournalPage returns up to limit rows after the cursor since, oldest first — of the kind, the token and the
// bundle named, any of them left out — and the head: the newest number a row took, where the next page begins
// when this one is the last. has_more says a row stands after this page. A limit of zero or less is no rows,
// and the head still.
func (s *Store) JournalPage(ctx context.Context, since int64, limit int, kind, tokenID, bundle string) (rows []store.JournalEntry, head int64, hasMore bool, err error) {
	return s.JournalPageIn(ctx, since, limit, &store.JournalFilter{Kind: kind, TokenID: tokenID, Bundle: bundle})
}

// JournalPageIn is JournalPage narrowed besides by the filter's account and bases: the rows of the account's own
// calls and every row of the bases named, ORed — and the page's own filters, kind, token and bundle, ANDed over
// them. A filter left empty narrows nothing, and the statement is the page's one.
func (s *Store) JournalPageIn(ctx context.Context, since int64, limit int, f *store.JournalFilter) (rows []store.JournalEntry, head int64, hasMore bool, err error) {
	conds, args := []string{"seq > $1"}, []any{max(since, 0)}
	for _, equal := range []struct{ column, value string }{{"kind", f.Kind}, {"token_id", f.TokenID}, {"bundle", f.Bundle}} {
		if equal.value != "" {
			args = append(args, equal.value)
			conds = append(conds, fmt.Sprintf("%s = $%d", equal.column, len(args)))
		}
	}
	var kept []string
	if f.Account != "" {
		args = append(args, f.Account)
		kept = append(kept, fmt.Sprintf(accountRowsSQL, len(args), len(args)))
	}
	if len(f.Bundles) > 0 {
		args = append(args, f.Bundles)
		kept = append(kept, fmt.Sprintf("bundle = ANY($%d)", len(args)))
	}
	if len(kept) > 0 {
		conds = append(conds, "("+strings.Join(kept, " OR ")+")")
	}
	// One row more than the page says whether more stand after it.
	args = append(args, max(limit, 0)+1)
	statement := journalPageSQL + strings.Join(conds, " AND ") + fmt.Sprintf(` ORDER BY seq LIMIT $%d) AS p ON true ORDER BY p.seq`, len(args))
	out, head, err := s.journalRows(ctx, statement, args...)
	if err != nil {
		return nil, 0, false, err
	}
	if limit <= 0 {
		return []store.JournalEntry{}, head, false, nil
	}
	// The statement read one row more than the page: it stands after this page.
	return out[:min(len(out), limit)], head, len(out) > limit, nil
}

// journalRows reads the statement's page and the head. An empty page is an empty list — never a nil one,
// which the routes would answer as null where the baseline answers [].
func (s *Store) journalRows(ctx context.Context, statement string, args ...any) (rows []store.JournalEntry, head int64, err error) {
	r, err := s.db.QueryContext(ctx, statement, args...) // the statement is made of this file's constants; every value is a parameter
	if err != nil {
		return nil, 0, fmt.Errorf("journal: %w", mapErr(err))
	}
	defer func() { _ = r.Close() }()
	out := []store.JournalEntry{}
	for r.Next() {
		var (
			e       store.JournalEntry
			at      sql.NullTime
			seq     sql.NullInt64
			targets string
		)
		if err := r.Scan(&seq, &at, &e.TokenID, &e.Actor, &e.Kind, &e.Name, &e.Bundle, &e.Target, &targets, &e.Status, &e.Ms, &head); err != nil {
			return nil, 0, fmt.Errorf("journal: %w", mapErr(err))
		}
		if seq.Valid {
			keys, err := keysOf(targets)
			if err != nil {
				return nil, 0, err
			}
			// A row with a key and no list — one older than the column, or one a route of the API wrote, which
			// reads one concept per route — answers a list of one; a call that reads no concept answers none.
			if len(keys) == 0 && e.Target != "" {
				keys = []string{e.Target}
			}
			if len(keys) == 0 {
				keys = nil
			}
			e.Seq, e.At, e.Targets = seq.Int64, utc(at.Time), keys
			out = append(out, e)
		}
	}
	if err := r.Err(); err != nil {
		return nil, 0, fmt.Errorf("journal: %w", mapErr(err))
	}
	return out, head, nil
}

// keysOf reads the text of a page's targets: a JSON list of keys, `[]` when the column is empty. A column
// that is not one is the store's error, and its text never leaves the package.
func keysOf(text string) ([]string, error) {
	var keys []string
	if err := json.Unmarshal([]byte(text), &keys); err != nil {
		return nil, fmt.Errorf("journal: %w", mapErr(err))
	}
	return keys, nil
}

// PruneJournal deletes up to limit rows older than before, the oldest first, and answers how many it took.
func (s *Store) PruneJournal(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	n, err := s.db.ExecContext(ctx, `DELETE FROM journal WHERE seq IN (
		SELECT seq FROM journal WHERE at < $1 ORDER BY at LIMIT $2)`, before.UTC(), limit)
	if err != nil {
		return 0, fmt.Errorf("prune journal: %w", mapErr(err))
	}
	gone, err := n.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune journal: %w", mapErr(err))
	}
	return int(gone), nil
}
