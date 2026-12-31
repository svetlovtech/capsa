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

// journalColumns is what a page selects of a row, in the order the page scans them. A row that names no bundle, or reads
// no concept, answers an empty string for the one it lacks. The targets come as the text of a JSON list —
// array_to_json's, `[]` when the column is empty — for the driver answers an array as bytes.
const journalColumns = `seq, at, token_id, actor, kind, name, COALESCE(bundle, '') AS bundle, COALESCE(target, '') AS target, array_to_json(targets)::text AS targets, status, ms, bytes`

// journalPageSQL reads one page of the journal and the head — the newest number a row took — in one statement,
// so the two are one snapshot. cond is made of this file's constants; every value is a parameter. An empty page
// answers one row of NULLs beside the head: the page's columns come back empty, and seq comes back NULL,
// which is how journalRows tells that row from a call's.
const journalPageSQL = `SELECT p.seq, p.at, COALESCE(p.token_id, ''), COALESCE(p.actor, ''), COALESCE(p.kind, ''),
	COALESCE(p.name, ''), COALESCE(p.bundle, ''), COALESCE(p.target, ''), COALESCE(p.targets, '[]'), COALESCE(p.status, ''), COALESCE(p.ms, 0), COALESCE(p.bytes, 0), h.value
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
	if _, err := s.db.ExecContext(ctx, `INSERT INTO journal (at, token_id, actor, kind, name, bundle, target, targets, status, ms, bytes)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $10::text[], $8, $9, $11)`,
		e.At.UTC(), e.TokenID, e.Actor, e.Kind, e.Name, e.Bundle, e.Target, e.Status, e.Ms, targets, max(e.Bytes, 0)); err != nil {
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
		if err := r.Scan(&seq, &at, &e.TokenID, &e.Actor, &e.Kind, &e.Name, &e.Bundle, &e.Target, &targets, &e.Status, &e.Ms, &e.Bytes, &head); err != nil {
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

// PruneJournal deletes up to limit rows older than before, the oldest first, and answers how many it took. A
// tool's row is deleted under the ledger's watermark alone: a row up to it is a row a fold counted, so none is
// deleted before the fold has counted it, and a journal never folded keeps every row a tool wrote. A route's row is
// no fold's — it carries no bytes — and its age alone deletes it (answer_ledger.go).
func (s *Store) PruneJournal(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	var gone int64
	err := s.transact(ctx, func(tx *sql.Tx) error {
		wm, _, folded, err := ledgerWatermark(ctx, tx)
		if err != nil {
			return err
		}
		// The watermark stands for counted rows alone: a fold moves it in the transaction that grows the ledger, so a
		// row at or under it is counted, whatever a fold that lands after this read does to the rows after it.
		under, args := `kind <> 'tool'`, []any{before.UTC()}
		if folded {
			under, args = `(kind <> 'tool' OR seq <= $2)`, append(args, wm)
		}
		args = append(args, limit)
		deleted, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM journal WHERE seq IN (
			SELECT seq FROM journal WHERE at < $1 AND %s ORDER BY at LIMIT $%d)`, under, len(args)), args...)
		if err != nil {
			return mapErr(err)
		}
		if gone, err = deleted.RowsAffected(); err != nil {
			return mapErr(err)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("prune journal: %w", err)
	}
	return int(gone), nil
}

// journalReadsHead is the head of the one statement of a base's reads: every answered call of the journal that
// named the bundle — the first parameter — and carries a concept's key, one row a key; a read of several
// documents keeps its list, a row with one key and no list answers that key, and a call that read no concept
// counts nowhere. A call counts when the journal screen classes its outcome an answer: a tool's `answered`, and
// a route's status under 400 — a refused or a failed call read nothing. The second and the third parameters
// narrow the rows to one caller and to one key; empty, they narrow nothing. The pairs are what a page groups: a
// caller and the document it read, the calls between them and the latest. The head is closed by the page's own
// tail, and the parameters after the head's three are the tail's.
const journalReadsHead = `WITH reads AS (
	SELECT j.token_id, j.actor, k.key, j.at
	FROM journal j
	CROSS JOIN LATERAL unnest(CASE WHEN cardinality(j.targets) > 0 THEN j.targets ELSE ARRAY[j.target] END) AS k(key)
	WHERE j.bundle = $1 AND k.key IS NOT NULL AND (j.status = 'answered' OR j.status ~ '^[1-3][0-9]{2}$')
		AND ($2::text = '' OR j.token_id = $2) AND ($3::text = '' OR k.key = $3)
), pairs AS (
	SELECT token_id, key, COUNT(*)::bigint AS reads, MAX(at) AS last,
		(array_agg(actor ORDER BY at DESC))[1] AS actor
	FROM reads GROUP BY token_id, key
), page AS (`

// The tails of the statement, one a page. Each answers a group's id, its name where it is a caller's, the other
// side's count, its reads and its latest — never NULL: a group with no read stands at the end of its figure. The
// page of the callers is the installation's tokens beside the journal: every token stands, with zero where no
// row of the journal names it, under the name the listing of the tokens answers it; a session is no row of the
// tokens and stands by the journal alone. A narrowed page groups the one side left — one caller's documents, or
// one document's readers — the head's filter having kept the one asked. The documents' page is the listing's
// keys — the fourth parameter: a row a key asked, its readers zero where no row of the journal stands for it.
const (
	journalReadsOfCallers = `
	SELECT COALESCE(g.id, t.id) AS id, COALESCE(g.actor, t.name) AS actor, COALESCE(g.other, 0)::bigint AS other,
		COALESCE(g.reads, 0)::bigint AS reads, COALESCE(g.last, '-infinity'::timestamptz) AS last
	FROM (SELECT token_id AS id, (array_agg(p.actor ORDER BY p.last DESC))[1] AS actor, COUNT(*)::bigint AS other,
		SUM(p.reads)::bigint AS reads, MAX(p.last) AS last FROM pairs p GROUP BY token_id) g
	FULL OUTER JOIN tokens t ON t.id = g.id`
	journalReadsOfDocuments = `
	SELECT key AS id, ''::text AS actor, 0::bigint AS other, SUM(reads)::bigint AS reads,
		COALESCE(MAX(last), '-infinity'::timestamptz) AS last
	FROM pairs GROUP BY key`
	journalReadsOfReaders = `
	SELECT token_id AS id, (array_agg(actor ORDER BY last DESC))[1] AS actor, 0::bigint AS other, SUM(reads)::bigint AS reads,
		COALESCE(MAX(last), '-infinity'::timestamptz) AS last
	FROM pairs GROUP BY token_id`
	journalReadsOfKeys = `
	SELECT k.key AS id, ''::text AS actor, COUNT(p.token_id)::bigint AS other, COALESCE(SUM(p.reads), 0)::bigint AS reads,
		COALESCE(MAX(p.last), '-infinity'::timestamptz) AS last
	FROM unnest($4::text[]) AS k(key) LEFT JOIN pairs p ON p.key = k.key GROUP BY k.key`
)

// journalReadsPage closes the statement of a paged side: the rows after the cursor — the fourth, the fifth and
// the sixth parameters: the reads and the latest of its last row (NULL where that row was never read) and its id —
// in the page's order, cut by the seventh; the eighth says it is the first page, where no cursor stands. A row
// stands after the cursor when it has fewer reads, or as many and an older latest, or as many, the same latest
// and a greater id.
const journalReadsPage = `)
SELECT x.id, x.actor, x.other, x.reads, NULLIF(x.last, '-infinity'::timestamptz)
FROM page x
WHERE $8::boolean OR (x.reads, x.last) < ($4, COALESCE($5::timestamptz, '-infinity'::timestamptz))
	OR (x.reads = $4 AND x.last = COALESCE($5::timestamptz, '-infinity'::timestamptz) AND x.id > $6::text)
ORDER BY x.reads DESC, x.last DESC, x.id
LIMIT $7`

// journalReadsOfKeysPage closes the statement of the listing's keys: a row a key asked.
const journalReadsOfKeysPage = `)
SELECT x.id, x.actor, x.other, x.reads, NULLIF(x.last, '-infinity'::timestamptz) FROM page x`

// A group of a page as the statement answers it, before the page's side says which field is whose.
type journalReadGroup struct {
	id    string
	actor string
	other int64
	reads int64
	at    *time.Time
}

// journalGroups runs one statement of a base's reads — the head, a tail and its close — and answers its
// groups. The first three values are the head's: the bundle, the caller and the key. The fourth is the keys of the
// listing's page, the only tail that reads it; the rest are a paged side's: the cursor's reads, its latest and its
// id, the limit and whether the page is the first.
func (s *Store) journalGroups(ctx context.Context, statement, slug, tokenID, path string, keys []string, reads int64, at any, id string, limit int, first bool) ([]journalReadGroup, error) {
	args := []any{slug, tokenID, path}
	if keys != nil {
		args = append(args, keys)
	} else {
		args = append(args, reads, at, id, limit, first)
	}
	rs, err := s.db.QueryContext(ctx, statement, args...) // the statement is made of this file's constants; every value is a parameter
	if err != nil {
		return nil, fmt.Errorf("journal reads: %w", mapErr(err))
	}
	defer func() { _ = rs.Close() }()
	out := []journalReadGroup{}
	for rs.Next() {
		var (
			g  journalReadGroup
			ts sql.NullTime
		)
		if err := rs.Scan(&g.id, &g.actor, &g.other, &g.reads, &ts); err != nil {
			return nil, fmt.Errorf("journal reads: %w", mapErr(err))
		}
		if ts.Valid {
			t := utc(ts.Time)
			g.at = &t
		}
		out = append(out, g)
	}
	if err := rs.Err(); err != nil {
		return nil, fmt.Errorf("journal reads: %w", mapErr(err))
	}
	return out, nil
}

// JournalReads is one page of a base's reads, by the query's side. The page of the callers is the installation's
// tokens beside the journal's figures, zero where no row stands: a token that read nothing of the base is last,
// after every reader. A narrowed page — one caller's documents, or one document's readers — is that side alone,
// in the same order. Under ReadsByDocument with no Path the page is the keys': a row a key, with its readers and
// no next. One statement; no content is read — the journal keeps identifiers alone.
func (s *Store) JournalReads(ctx context.Context, q store.JournalReadsQuery) (*store.JournalReadsPage, error) { //nolint:gocritic // the interface takes a query by value, as the listings take theirs
	byDocument := q.By == store.ReadsByDocument
	narrowed := q.TokenID != "" || q.Path != ""
	if byDocument && !narrowed {
		keys := q.Keys
		if keys == nil {
			keys = []string{}
		}
		groups, err := s.journalGroups(ctx, journalReadsHead+journalReadsOfKeys+journalReadsOfKeysPage, q.Slug, "", "", keys, 0, nil, "", 0, true)
		if err != nil {
			return nil, err
		}
		rows := make([]store.JournalReadsRow, 0, len(groups))
		for _, g := range groups {
			rows = append(rows, store.JournalReadsRow{Path: g.id, Readers: g.other, Reads: g.reads, LastReadAt: g.at})
		}
		return &store.JournalReadsPage{Rows: rows}, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > store.JournalReadsLimit {
		limit = store.JournalReadsLimit
	}
	tail := journalReadsOfCallers
	if byDocument {
		tail = journalReadsOfReaders
	} else if narrowed {
		tail = journalReadsOfDocuments
	}
	var at any // NULL: the cursor's row was never read
	if !q.After.At.IsZero() {
		at = q.After.At.UTC()
	}
	groups, err := s.journalGroups(ctx, journalReadsHead+tail+journalReadsPage, q.Slug, q.TokenID, q.Path, nil, q.After.Reads, at, q.After.ID, limit+1, q.After.ID == "")
	if err != nil {
		return nil, err
	}
	// No capacity is asked of the page: its size is the caller's limit, bounded above by JournalReadsLimit,
	// and a page is appended row by row — a hundred rows cost nothing to grow. The rows are never nil: an
	// empty page answers an empty array, not JSON's null.
	out := &store.JournalReadsPage{Rows: []store.JournalReadsRow{}}
	for _, g := range groups[:min(len(groups), limit)] {
		r := store.JournalReadsRow{Reads: g.reads, LastReadAt: g.at}
		if byDocument || !narrowed {
			r.TokenID, r.Actor, r.Documents = g.id, g.actor, g.other
		} else {
			r.Path = g.id
		}
		out.Rows = append(out.Rows, r)
	}
	if len(groups) > limit {
		// One row more than the limit stood: the next page begins after the last row kept.
		last := out.Rows[len(out.Rows)-1]
		out.Next = store.JournalReadsCursor{Reads: last.Reads, ID: last.TokenID + last.Path} // the one of them the page's side answers
		if last.LastReadAt != nil {
			out.Next.At = *last.LastReadAt
		}
	}
	return out, nil
}
