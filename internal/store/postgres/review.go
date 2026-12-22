package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The review's reason source_changed — its candidates read from the links, the versions and the marks — and
// the marks' writes, each with its audit row in the same transaction.

const opReview = "review"

// reviewEdgeKinds are the links a note gives its sources: the three edges the reason reads. A dependency is a
// task's, and a supersession a chain of its own: neither says a note cites a rule. A type whose concepts are never
// current knowledge is left out by the store's own list, never by a literal.
var reviewEdgeKinds = []string{okf.EdgeLink, okf.EdgeSource, okf.EdgeResource}

// reviewJoinSQL is one row a (note, changed source): a base's current notes joined to the sources of the same
// base that were written after the note's last write. Newer is by the stamp of a write — now(), the start of
// its transaction — and not by the order two commits stand in: a source whose transaction began after the
// note's and ended before it is the newer here, and the note stands a candidate until it is written again.
// The parameters: the edge kinds, the types whose concepts are never current knowledge, the base, the statuses that
// are — each a list, crossed as a parameter. The targets are one set before the aggregation: a note
// that links a concept as a link and names it as a resource has that source once. A self-link is none; a link to
// a concept that is gone stands in no row of concepts. The join is one step deep, so a cycle ends by construction.
const reviewJoinSQL = `FROM concepts n
	CROSS JOIN LATERAL (SELECT DISTINCT l.dst_id FROM links l WHERE l.src_id = n.id AND l.kind = ANY($1::text[])) t
	JOIN concepts s ON s.id = t.dst_id AND s.bundle_id = n.bundle_id AND s.updated_at > n.updated_at AND s.type <> ALL($2::text[])
		AND s.deleted_at IS NULL
	WHERE n.bundle_id = $3 AND n.deleted_at IS NULL AND n.status = ANY($4::text[]) AND n.type <> ALL($2::text[]) AND n.id <> s.id`

// reviewCandidatesSQL names, once, the candidates of a base: the join aggregated, one row a note with the
// sources that changed as a mark keeps them.
const reviewCandidatesSQL = `SELECT n.id, n.path, n.type, n.status, n.version, n.updated_at,
		count(*) AS sources_changed, min(s.updated_at) AS oldest_change,
		jsonb_agg(jsonb_build_object('path', s.path, 'version', s.version) ORDER BY s.path) AS sources
	` + reviewJoinSQL + `
	GROUP BY n.id`

// reviewNoteSourcesSQL is the candidate's own query for one note, by its path: the sources that changed, as
// they stand, their rows held FOR SHARE from here to the commit.
const reviewNoteSourcesSQL = `SELECT s.path, s.version ` + reviewJoinSQL + ` AND n.path = $5
	ORDER BY s.path
	FOR SHARE OF s`

// reviewOpenSQL is a candidate the base still asks about: no mark stands for the revisions it is in — the
// mark's note version and sources being the candidate's own. reviewStandingSQL is the other list of the reason:
// the marks that still stand for the revisions their notes are in — the candidates the open read leaves out, a
// reviewer's reviewed — until a source or the note is written again. The mark is looked up by the table's key.
const reviewOpenSQL = `SELECT c.* FROM candidates c
	WHERE NOT EXISTS (SELECT 1 FROM review_marks m
		WHERE m.bundle_id = $3 AND m.path = c.path AND m.note_version = c.version AND m.sources = c.sources)`

const reviewStandingSQL = `SELECT c.* FROM candidates c
	WHERE EXISTS (SELECT 1 FROM review_marks m
		WHERE m.bundle_id = $3 AND m.path = c.path AND m.note_version = c.version AND m.sources = c.sources)`

// reviewSourceChangedSQL is one page of a list of the reason behind a path — open, the candidates the base still
// asks about, or standing, the marks that still stand — each with the version of the note the log holds below
// the one that stands — the newest an import did not write, the one that stood before the change — and both
// counts of the base, of the same walk: how many candidates are open and how many marks stand. The page is cut
// first, behind its path and by its limit, and the lateral join is made for its rows alone. The mark is joined
// where it stands for the row's revisions: on every row of the standing list, on none of the open one. list is
// one of the two CTEs, by name.
func reviewSourceChangedSQL(list string) string {
	return `WITH candidates AS MATERIALIZED (` + reviewCandidatesSQL + `),
	open AS MATERIALIZED (` + reviewOpenSQL + `),
	standing AS MATERIALIZED (` + reviewStandingSQL + `),
	page AS MATERIALIZED (SELECT listed.* FROM ` + list + ` listed
		WHERE ($5 = '' OR listed.path > $5)
		ORDER BY listed.path
		LIMIT $6)
	SELECT page.path, page.type, page.status, page.version, page.updated_at, page.sources, page.oldest_change,
		(SELECT count(*) FROM open) AS open_total, (SELECT count(*) FROM standing) AS standing_total,
		prior.version, prior.data->>'content', m.mark, m.marked_by, m.marked_at
	FROM page
	LEFT JOIN review_marks m ON m.bundle_id = $3 AND m.path = page.path AND m.note_version = page.version
		AND m.sources = page.sources
	LEFT JOIN LATERAL (
		SELECT v.version, v.data FROM versions v
		WHERE v.concept_id = page.id AND v.version < page.version AND NOT v.imported
		ORDER BY v.version DESC LIMIT 1
	) prior ON true
	ORDER BY page.path`
}

// reviewSourceList is the read of one list of the reason: a page behind a path, and the base's two counts. The
// counts stand on every row of a page; an empty page has none to read them from, and they are then read behind
// no path from either list — the asked one first — and are zero when neither holds a row.
func (s *Store) reviewSourceList(ctx context.Context, list, bundleID, after string, limit int) ([]store.ReviewSourceChange, store.ReviewCounts, error) {
	if limit < 1 {
		return []store.ReviewSourceChange{}, store.ReviewCounts{}, nil
	}
	page, counts, err := s.queryReview(ctx, list, bundleID, after, limit)
	if err != nil || len(page) > 0 {
		return page, counts, err
	}
	for _, l := range []string{list, reviewOtherList[list]} {
		if page, counts, err = s.queryReview(ctx, l, bundleID, "", 1); err != nil || len(page) > 0 {
			return []store.ReviewSourceChange{}, counts, err
		}
	}
	return page, counts, nil
}

// reviewOtherList names the list beside a list of the reason.
var reviewOtherList = map[string]string{"open": "standing", "standing": "open"}

// queryReview reads a page of one list of the reason with the base's counts on each of its rows.
func (s *Store) queryReview(ctx context.Context, list, bundleID, after string, limit int) ([]store.ReviewSourceChange, store.ReviewCounts, error) {
	current, neverCurrent := s.currentLists()
	rows, err := s.db.QueryContext(ctx, reviewSourceChangedSQL(list), reviewEdgeKinds, neverCurrent, bundleID, current, after, limit)
	if err != nil {
		return nil, store.ReviewCounts{}, fmt.Errorf("%s: the candidates of source_changed: %w", opReview, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.ReviewSourceChange{}
	counts := store.ReviewCounts{}
	for rows.Next() {
		var (
			c       store.ReviewSourceChange
			sources []byte
			oldest  time.Time
			prior   struct {
				version sql.NullInt64
				content sql.NullString
			}
			mark struct {
				word sql.NullString // NULL on a row of the open list: no mark is joined there
				by   sql.NullString
				at   sql.NullTime
			}
		)
		if err := rows.Scan(&c.Path, &c.Type, &c.Status, &c.Version, &c.UpdatedAt, &sources, &oldest, &counts.Open, &counts.Standing,
			&prior.version, &prior.content, &mark.word, &mark.by, &mark.at); err != nil {
			return nil, store.ReviewCounts{}, fmt.Errorf("%s: the candidates of source_changed: %w", opReview, mapErr(err))
		}
		if err := json.Unmarshal(sources, &c.Sources); err != nil {
			return nil, store.ReviewCounts{}, fmt.Errorf("%s: the sources of a candidate: %w", opReview, mapErr(err))
		}
		c.OldestChangeAt = oldest
		c.Digest = store.ReviewDigest(c.Sources)
		if prior.version.Valid {
			c.PriorVersion, c.PriorContent = int(prior.version.Int64), prior.content.String
		}
		if mark.at.Valid {
			c.Mark, c.MarkedBy, c.MarkedAt = mark.word.String, mark.by.String, mark.at.Time
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, store.ReviewCounts{}, fmt.Errorf("%s: the candidates of source_changed: %w", opReview, mapErr(err))
	}
	return out, counts, nil
}

// ReviewSourceChanged answers the candidates of the reason source_changed of one base by path behind after, at
// most limit, and the base's counts: a candidate marked for the revisions it stands in is none of the page's.
func (s *Store) ReviewSourceChanged(ctx context.Context, bundleID, after string, limit int) ([]store.ReviewSourceChange, store.ReviewCounts, error) {
	return s.reviewSourceList(ctx, "open", bundleID, after, limit)
}

// ReviewMarkedStanding answers the marks of one base that still stand for the revisions their notes are in, by
// path behind after, at most limit, and the base's counts: each row with its mark — the word, the hand and the
// time. The note's path and sources being the ones they were left on, these are the candidates the open read
// leaves out; a note or a source written since takes the mark's row out of this list, and stands the candidate
// in the open one.
func (s *Store) ReviewMarkedStanding(ctx context.Context, bundleID, after string, limit int) ([]store.ReviewSourceChange, store.ReviewCounts, error) {
	return s.reviewSourceList(ctx, "standing", bundleID, after, limit)
}

// setReviewMarkSQL writes a mark's row where it stands and brings it in where it does not.
const setReviewMarkSQL = `INSERT INTO review_marks (bundle_id, path, note_version, mark, sources, marked_by, marked_at)
	VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)
	ON CONFLICT (bundle_id, path) DO UPDATE SET note_version = EXCLUDED.note_version, mark = EXCLUDED.mark,
		sources = EXCLUDED.sources, marked_by = EXCLUDED.marked_by, marked_at = EXCLUDED.marked_at`

// reviewMarkDetail is an audit row's detail of a mark: the caller's identifiers, then the note's version, the
// mark and how many sources it was left with.
func reviewMarkDetail(extra map[string]any, version int, mark string, sources int) map[string]any {
	detail := maps.Clone(extra)
	if detail == nil {
		detail = map[string]any{}
	}
	detail["version"], detail["mark"], detail["sources"] = version, mark, sources
	return detail
}

// SetReviewMark writes a mark of one candidate and its audit row in one transaction — reviewMarkTx —: the row,
// then the audit row by auditRow, last; a row that stands is written over. The store knows no reason: the mark's
// word is the service's to check.
func (s *Store) SetReviewMark(ctx context.Context, m *store.ReviewMark, audit store.AuditRow) error {
	current, neverCurrent := s.currentLists()
	return s.transact(ctx, func(tx *sql.Tx) error { return reviewMarkTx(ctx, tx, m, audit, current, neverCurrent) })
}

// reviewMarkTx is the transaction of a mark, from its first statement to its last. The base's registry row is
// held first (holdBase). The note's path is looked up in the base before anything is written: a path of another
// base, none, or a note in the trash is ErrNotFound and writes no row. The revisions follow the house's rule of a
// write: the note's version is compared with what stands, and the note's changed sources are read again by the
// candidate's own query and digested (store.ReviewDigest); one that moved since the candidate was answered is
// ErrVersionConflict — nothing is written; the same revisions, written again, succeed. The note's row and every
// source's row are held FOR SHARE from their read to the commit: a delete or a write of one of them waits for
// this transaction, and a mark that comes after either reads what stands — the source gone, or at another
// version — and writes nothing. So no mark outlives a prune of its source, and no stale mark replaces a newer.
// The mark is written with the sources the store read, whole: never a truncated set.
func reviewMarkTx(ctx context.Context, tx *sql.Tx, m *store.ReviewMark, audit store.AuditRow, current, neverCurrent []string) error {
	if err := holdBase(ctx, tx, m.BundleID); err != nil {
		return fmt.Errorf("%s: %w", opReview, err)
	}
	b, err := bundleOfID(ctx, tx, m.BundleID)
	if err != nil {
		return err
	}
	var standing int
	err = tx.QueryRowContext(ctx, `SELECT version FROM concepts WHERE bundle_id = $1 AND path = $2 AND deleted_at IS NULL FOR SHARE`, m.BundleID, m.Path).Scan(&standing)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("%s: the note of a mark: %w", opReview, mapErr(err))
	}
	if standing != m.Version {
		return store.ErrVersionConflict
	}
	rows, err := tx.QueryContext(ctx, reviewNoteSourcesSQL, reviewEdgeKinds, neverCurrent, m.BundleID, current, m.Path)
	if err != nil {
		return fmt.Errorf("%s: the sources of a mark: %w", opReview, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	sources := []store.ReviewSource{}
	for rows.Next() {
		var src store.ReviewSource
		if err := rows.Scan(&src.Path, &src.Version); err != nil {
			return fmt.Errorf("%s: the sources of a mark: %w", opReview, mapErr(err))
		}
		sources = append(sources, src)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%s: the sources of a mark: %w", opReview, mapErr(err))
	}
	if len(sources) == 0 || store.ReviewDigest(sources) != m.Digest {
		return store.ErrVersionConflict
	}
	raw, err := json.Marshal(sources) //nolint:errchkjson // paths and versions
	if err != nil {
		return fmt.Errorf("%s: the sources of a mark: %w", opReview, err)
	}
	if _, err := tx.ExecContext(ctx, setReviewMarkSQL, m.BundleID, m.Path, m.Version, m.Mark, raw, m.MarkedBy, m.MarkedAt); err != nil {
		return fmt.Errorf("%s: the mark: %w", opReview, mapErr(err))
	}
	return auditRow(ctx, tx, audit, b, m.Path, reviewMarkDetail(audit.Extra, m.Version, m.Mark, len(sources)))
}

// clearReviewMarksSQL deletes every mark of the base whose note or whose sources name the path.
const clearReviewMarksSQL = `DELETE FROM review_marks m
	WHERE m.bundle_id = $1 AND (m.path = $2 OR EXISTS (SELECT 1 FROM jsonb_array_elements(m.sources) s WHERE s->>'path' = $2))`

// clearReviewMarksOf deletes, in the caller's transaction, the marks a deleted concept takes with it: the mark
// whose note it was, and the marks whose sources named it. A concept that returns under the same path is another
// one, and its versions begin again: without this, a source recreated at the version an old mark kept would
// stand as reviewed on the strength of that mark.
func clearReviewMarksOf(ctx context.Context, tx *sql.Tx, bundleID, path string) error {
	if _, err := tx.ExecContext(ctx, clearReviewMarksSQL, bundleID, path); err != nil {
		return fmt.Errorf("%s: the marks of a deleted concept: %w", opReview, mapErr(err))
	}
	return nil
}

// ClearReviewMark deletes the mark of the note's path in the base and writes its audit row in the same
// transaction, the base's registry row held first (holdBase). A mark gone meanwhile is ErrNotFound and writes no
// row.
func (s *Store) ClearReviewMark(ctx context.Context, bundleID, path string, audit store.AuditRow) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		if err := holdBase(ctx, tx, bundleID); err != nil {
			return fmt.Errorf("%s: %w", opReview, err)
		}
		out, err := tx.ExecContext(ctx, `DELETE FROM review_marks WHERE bundle_id = $1 AND path = $2`, bundleID, path)
		if err != nil {
			return fmt.Errorf("%s: the mark: %w", opReview, mapErr(err))
		}
		if n, err := out.RowsAffected(); err != nil || n == 0 {
			return store.ErrNotFound
		}
		b, err := bundleOfID(ctx, tx, bundleID)
		if err != nil {
			return err
		}
		return auditRow(ctx, tx, audit, b, path, audit.Extra)
	})
}

// bundleOfID is the bundle stored under the id, for the audit row of a write that knows a base by its id alone.
func bundleOfID(ctx context.Context, q querier, id string) (*store.Bundle, error) {
	b, err := scanBundle(q.QueryRowContext(ctx, `SELECT `+bundleColumns+` FROM bundles WHERE id = $1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: the base of a mark: %w", opReview, mapErr(err))
	}
	return b, nil
}
