package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept's reads are one row of concept_reads. The row records use, not knowledge: it is grown, never audited
// and in no feed, and no statement of a search names it.

// growReadsSQL grows every concept's row in one statement: a row that stands is grown where it stands, and one that
// does not is made with its delta. The join leaves out a concept that is not there, so one gone among many loses
// none of the others. Two writers of one row leave the sum of their deltas. The stamps are the server's clock, and
// GREATEST keeps the later of what stood and what came.
const growReadsSQL = `INSERT INTO concept_reads (concept_id, shown_vector, shown_word, shown_w, opened, last_shown_at, last_opened_at)
SELECT u.id, u.v, u.w, u.d, u.o,
	CASE WHEN u.v + u.w > 0 THEN clock_timestamp() END,
	CASE WHEN u.o > 0 THEN clock_timestamp() END
FROM unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::bigint[], $5::bigint[]) AS u(id, v, w, d, o)
	JOIN concepts c ON c.id = u.id
ON CONFLICT (concept_id) DO UPDATE SET
	shown_vector = concept_reads.shown_vector + EXCLUDED.shown_vector,
	shown_word = concept_reads.shown_word + EXCLUDED.shown_word,
	shown_w = concept_reads.shown_w + EXCLUDED.shown_w,
	opened = concept_reads.opened + EXCLUDED.opened,
	last_shown_at = GREATEST(concept_reads.last_shown_at, EXCLUDED.last_shown_at),
	last_opened_at = GREATEST(concept_reads.last_opened_at, EXCLUDED.last_opened_at)`

// growReadsWeeklySQL grows the same rows of the record of the weeks, in the week the caller names: a row that stands
// is grown where it stands, and one that does not is made with its delta. The read writes its own week; two writers
// of one row leave the sum of their deltas. No stamps: the week is the row's.
const growReadsWeeklySQL = `INSERT INTO concept_reads_weekly (concept_id, week, shown_vector, shown_word, shown_w, opened)
SELECT u.id, $6, u.v, u.w, u.d, u.o FROM unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::bigint[], $5::bigint[]) AS u(id, v, w, d, o)
	JOIN concepts c ON c.id = u.id
ON CONFLICT (concept_id, week) DO UPDATE SET
	shown_vector = concept_reads_weekly.shown_vector + EXCLUDED.shown_vector,
	shown_word = concept_reads_weekly.shown_word + EXCLUDED.shown_word,
	shown_w = concept_reads_weekly.shown_w + EXCLUDED.shown_w,
	opened = concept_reads_weekly.opened + EXCLUDED.opened`

// GrowReads adds each delta to the row of its concept, every row in one statement — and, in the same transaction and
// under the same guard, to the concept's row of the record of the weeks for the week the caller names: each read
// writes its own week. A statement may not touch one row twice, so the deltas of one concept are summed before they
// are sent; a delta of nothing makes no row, in either table. The send options change nothing: a statement is always
// awaited. The rows grow no counter and write no audit row, so the change feed never shows them.
func (s *Store) GrowReads(ctx context.Context, deltas []store.ReadDelta, week time.Time, _ ...store.SendOption) error {
	merged := make(map[int64]store.ReadDelta, len(deltas))
	for _, d := range deltas {
		if d.ConceptID <= 0 || d == (store.ReadDelta{ConceptID: d.ConceptID}) {
			continue
		}
		sum, seen := merged[d.ConceptID]
		if !seen {
			sum.ConceptID = d.ConceptID
		}
		sum.ShownVector, sum.ShownWord = sum.ShownVector+d.ShownVector, sum.ShownWord+d.ShownWord
		sum.ShownW, sum.Opened = sum.ShownW+d.ShownW, sum.Opened+d.Opened
		merged[d.ConceptID] = sum
	}
	if len(merged) == 0 {
		return nil
	}
	var ids, vectors, words, weights, opened []int64
	for _, id := range slices.Sorted(maps.Keys(merged)) {
		d := merged[id]
		ids, vectors, words = append(ids, id), append(vectors, d.ShownVector), append(words, d.ShownWord)
		weights, opened = append(weights, d.ShownW), append(opened, d.Opened)
	}
	// A count is a write of a base's rows, and takes the guard of one: the registry's rows of the concepts' bases
	// are held FOR SHARE to the commit, so a move waits for a count in flight — its rows are in the copy — and a
	// count that waits for a move answers ErrMoved and grows nothing in the home — neither the counters nor the
	// record of the weeks. The service counts it as lost.
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := holdConceptsBase(ctx, tx, ids); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, growReadsSQL, ids, vectors, words, weights, opened); err != nil {
			return mapErr(err)
		}
		if _, err := tx.ExecContext(ctx, growReadsWeeklySQL, ids, vectors, words, weights, opened, week); err != nil {
			return mapErr(err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("concept reads: %w", err)
	}
	return nil
}

// readsColumns is what a read of one row selects.
const readsColumns = `concept_id, shown_vector, shown_word, shown_w, opened, last_shown_at, last_opened_at`

// scanReads decodes one row of readsColumns: the concept's id and its reads, the stamps absent where no show or no
// opening ever came.
func scanReads(scan func(dest ...any) error) (int64, store.Reads, error) {
	var (
		id            int64
		r             store.Reads
		shown, opened sql.Null[time.Time]
	)
	if err := scan(&id, &r.ShownVector, &r.ShownWord, &r.ShownW, &r.Opened, &shown, &opened); err != nil {
		return 0, r, mapErr(err)
	}
	if shown.Valid {
		at := utc(shown.V)
		r.LastShownAt = &at
	}
	if opened.Valid {
		at := utc(opened.V)
		r.LastOpenedAt = &at
	}
	return id, r, nil
}

// pathReadsSQL is the one statement of PathReads: the rows of a bundle's live concepts at the paths asked. The join
// reads concepts by the bundle and the path, and concept_reads by the concept's id.
const pathReadsSQL = `SELECT c.path, r.shown_vector, r.shown_word, r.shown_w, r.opened, r.last_shown_at, r.last_opened_at
FROM concept_reads r JOIN concepts c ON c.id = r.concept_id AND c.deleted_at IS NULL WHERE c.bundle_id = $1 AND c.path = ANY($2)`

// PathReads is ConceptReads by the path: the reads of each live concept of the bundle at a path of the list that has
// a row, by the path as the store keeps it — one statement, however many paths are asked. A concept without a row —
// never read —, one in the trash and a path of another bundle are absent: the caller reads no row as never read.
func (s *Store) PathReads(ctx context.Context, bundleID string, paths []string) (map[string]store.Reads, error) {
	out := make(map[string]store.Reads, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, pathReadsSQL, bundleID, paths)
	if err != nil {
		return nil, fmt.Errorf("concept reads: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			path          string
			r             store.Reads
			shown, opened sql.Null[time.Time]
		)
		if err := rows.Scan(&path, &r.ShownVector, &r.ShownWord, &r.ShownW, &r.Opened, &shown, &opened); err != nil {
			return nil, fmt.Errorf("concept reads: %w", mapErr(err))
		}
		if shown.Valid {
			at := utc(shown.V)
			r.LastShownAt = &at
		}
		if opened.Valid {
			at := utc(opened.V)
			r.LastOpenedAt = &at
		}
		out[path] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("concept reads: %w", mapErr(err))
	}
	return out, nil
}

// ConceptReads returns the reads of each concept of the list that has a row, by its id. A concept without a row —
// never read — is absent from the answer, and so is one in the trash.
func (s *Store) ConceptReads(ctx context.Context, conceptIDs []int64) (map[int64]store.Reads, error) {
	out := make(map[int64]store.Reads, len(conceptIDs))
	if len(conceptIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+readsColumns+` FROM concept_reads r
	JOIN concepts c ON c.id = r.concept_id AND c.deleted_at IS NULL WHERE r.concept_id = ANY($1)`, conceptIDs)
	if err != nil {
		return nil, fmt.Errorf("concept reads: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		id, r, err := scanReads(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("concept reads: %w", err)
		}
		out[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("concept reads: %w", mapErr(err))
	}
	return out, nil
}

// readsListingColumns is what a listing with reads selects: the listing's columns and the key, then the four figures
// and the two stamps — 0 and absent where no row stands.
const readsListingColumns = `c.bundle_id, c.path, c.type, COALESCE(c.data->>'title', ''), COALESCE(c.data->>'description', ''), c.status, c.version, c.updated_at, ` + bodyHead + `, ` + contentBytes + `, c.key,
	COALESCE(r.shown_vector, 0), COALESCE(r.shown_word, 0), COALESCE(r.shown_w, 0), COALESCE(r.opened, 0), r.last_shown_at, r.last_opened_at`

// sortExpr is the expression a listing by reads orders by, and whether it is a stamp — absent for a concept never
// read. The counts are exact integers: use is a direct read weighed like one first place, in thousandths.
func sortExpr(sort store.ReadSort) (expr string, stamp bool) {
	switch sort {
	case store.ReadByUse:
		return `(COALESCE(r.opened, 0) * 1000 + COALESCE(r.shown_w, 0))`, false
	case store.ReadByOpened:
		return `COALESCE(r.opened, 0)`, false
	case store.ReadByShown:
		return `(COALESCE(r.shown_vector, 0) + COALESCE(r.shown_word, 0))`, false
	case store.ReadByLastRead:
		return `GREATEST(r.last_shown_at, r.last_opened_at)`, true
	case store.ReadByPath:
		return `c.key`, false
	}
	return "", false
}

// readsStatement is the statement of one page of a listing with reads, ordered as the query asks. The page is cut
// in the database, in one statement over the bundle's concepts and their rows: the figure is not sorted in the
// process. The key is the second column of every order, so the cursor is a place that repeats no row and skips none
// that stood still. By the stamp, a concept never read is the oldest: the first in the ascending order and the last
// in the descending, and the cursor of one is told from the cursor of a stamped row by its zero time. The
// listing's default — no type asked, the current statuses alone — leaves out a type whose concepts are never
// current knowledge (neverCurrent), whatever status one stands at: the rule of the listing by path
// (listingQuery), and memory_list's door. Asked for the not-current, the page names every type, a Task too.
func readsStatement(slug string, q store.ReadQuery, after store.ReadCursor, limit int, current, neverCurrent []string) (query string, args []any) {
	var conds []string
	bind := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if q.Sort == "" {
		q.Sort = store.ReadByPath
	}
	hi := bundleEnd(slug)
	if end := keyAfterPrefix(slug + "/" + q.Prefix); end != "" {
		hi = end
	}
	expr, stamp := sortExpr(q.Sort)
	byPath := q.Sort == store.ReadByPath
	var keyCond string
	base := slug + "/" + q.Prefix
	// The concept whose path is the prefix itself is the range's lowest key: it sorts before the prefix's own bound.
	switch {
	case byPath && !q.Desc:
		keyCond = fmt.Sprintf(`c.key > %s AND c.key < %s`, bind(slug+"/"+max(after.Path, q.Prefix)), bind(hi))
		if q.Prefix != "" && q.Prefix > after.Path {
			keyCond = fmt.Sprintf(`(c.key = %s OR (%s))`, bind(base), keyCond)
		}
	case byPath:
		upper := hi
		if after.Path != "" {
			upper = slug + "/" + after.Path
		}
		keyCond = fmt.Sprintf(`c.key >= %s AND c.key < %s`, bind(base), bind(upper))
	default:
		// By a figure the cursor alone narrows the page: a row of the prefix is never cut out by its key.
		keyCond = fmt.Sprintf(`c.key >= %s AND c.key < %s`, bind(base), bind(hi))
	}
	conds = append(conds, keyCond)
	if !q.IncludeNotCurrent {
		conds = append(conds, fmt.Sprintf(`c.status = ANY(%s::text[])`, bind(current)))
		if len(neverCurrent) > 0 {
			conds = append(conds, fmt.Sprintf(`c.type <> ALL(%s::text[])`, bind(neverCurrent)))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(q.Where)) {
		conds = append(conds, strings.TrimPrefix(frontmatterIs(bind, k, q.Where[k]), ` AND `))
	}
	if q.Unopened {
		conds = append(conds, `COALESCE(r.opened, 0) = 0`)
	}
	if q.Unshown {
		conds = append(conds, `(COALESCE(r.shown_vector, 0) + COALESCE(r.shown_word, 0)) = 0`)
	}
	way, nulls := " ASC", ""
	if q.Desc {
		way = " DESC"
	}
	if stamp {
		// A concept never read is the oldest: first in the ascending order, last in the descending one.
		nulls = " NULLS FIRST"
		if q.Desc {
			nulls = " NULLS LAST"
		}
	}
	if after.Path != "" && (!byPath || !q.Desc) {
		// Parenthesised: the condition carries an OR, and without the brackets the prefix's and the status' bounds
		// would hold of its first arm alone.
		conds = append(conds, `(`+cursorCond(q, after, expr, stamp, bind(slug+"/"+after.Path), bind)+`)`)
	}
	query = `SELECT ` + readsListingColumns + ` FROM concepts c LEFT JOIN concept_reads r ON r.concept_id = c.id WHERE c.deleted_at IS NULL AND ` +
		strings.Join(conds, ` AND `) + fmt.Sprintf(` ORDER BY %s%s%s, c.key LIMIT %d`, expr, way, nulls, limit)
	return query, args
}

// readsListing runs one page of a listing with reads.
func (s *Store) readsListing(ctx context.Context, slug string, q store.ReadQuery, after store.ReadCursor, limit int) ([]store.ConceptWithReads, error) {
	current, never := s.currentLists()
	query, args := readsStatement(slug, q, after, limit, current, never)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.ConceptWithReads
	for rows.Next() {
		var (
			v             store.ConceptWithReads
			key           string
			shown, opened sql.Null[time.Time]
		)
		if err := rows.Scan(&v.BundleID, &v.Path, &v.Type, &v.Title, &v.Description, &v.Status, &v.Version, &v.UpdatedAt, &v.BodyHead, &v.Bytes, &key,
			&v.Reads.ShownVector, &v.Reads.ShownWord, &v.Reads.ShownW, &v.Reads.Opened, &shown, &opened); err != nil {
			return nil, mapErr(err)
		}
		if shown.Valid {
			at := utc(shown.V)
			v.Reads.LastShownAt = &at
		}
		if opened.Valid {
			at := utc(opened.V)
			v.Reads.LastOpenedAt = &at
		}
		v.UpdatedAt = utc(v.UpdatedAt)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// cursorCond is the condition that a page starts after the cursor: by the path, after its key; by a figure, the
// rows past its value in the query's way — and among rows of the same value, after its key, which is the ascending
// second column of both ways. By the stamp, a concept never read is placed as the order places it. key is the bound's
// parameter.
func cursorCond(q store.ReadQuery, after store.ReadCursor, expr string, stamp bool, key string, bind func(any) string) string {
	if q.Sort == store.ReadByPath {
		return `c.key > ` + key
	}
	past, same := fmt.Sprintf(`%s > %%s`, expr), fmt.Sprintf(`%s = %%s`, expr)
	if q.Desc {
		past = fmt.Sprintf(`%s < %%s`, expr)
	}
	if !stamp {
		bound := bind(after.N)
		return fmt.Sprintf(`%s OR (%s AND c.key > %s)`, fmt.Sprintf(past, bound), fmt.Sprintf(same, bound), key)
	}
	if after.At.IsZero() {
		if q.Desc {
			return fmt.Sprintf(`%s IS NULL AND c.key > %s`, expr, key)
		}
		return fmt.Sprintf(`%s IS NOT NULL OR c.key > %s`, expr, key)
	}
	bound := bind(after.At)
	cond := fmt.Sprintf(`%s OR (%s AND c.key > %s)`, fmt.Sprintf(past, bound), fmt.Sprintf(same, bound), key)
	if q.Desc {
		cond = fmt.Sprintf(`%s OR %s IS NULL`, cond, expr)
	}
	return cond
}

// ListConceptsByReads lists up to limit concepts of the bundle under the path prefix, each with its reads, after the
// cursor — ordered and filtered as the query asks, in one statement a page. A limit of zero or less is every one of
// them, read a page at a time. Not-current concepts are listed only on request, and a type whose concepts are
// never current knowledge — a Task — alike: left out of the default whatever status one stands at, and listed
// with the not-current asked.
func (s *Store) ListConceptsByReads(ctx context.Context, slug string, q store.ReadQuery, after store.ReadCursor, limit int) ([]store.ConceptWithReads, error) {
	var out []store.ConceptWithReads
	for {
		ask := listingPage
		if limit > 0 {
			ask = max(limit-len(out), 1)
		}
		rows, err := s.readsListing(ctx, slug, q, after, ask)
		if err != nil {
			return nil, fmt.Errorf("list concepts by reads: %w", err)
		}
		out = append(out, rows...)
		if len(rows) < ask || (limit > 0 && len(out) >= limit) {
			return out, nil
		}
		after = store.ReadCursorOf(&rows[len(rows)-1], q.Sort)
	}
}
