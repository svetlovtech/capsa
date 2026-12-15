package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The review's reason source_changed — its candidates read from the links, the versions and the marks — and
// the marks' writes, each with its audit row in the same transaction.

const opReview = "review"

// reviewEdgeKinds are the links a note gives its sources: the three edges the reason reads. A dependency is a
// task's, and a supersession a chain of its own: neither says a note cites a rule.
var reviewEdgeKinds = []string{okf.EdgeLink, okf.EdgeSource, okf.EdgeResource}

// reviewCandidatesSQL names, once, the candidates of a base: its current notes joined to the sources of the same
// base that were written after the note's last write, one row a note with the sources that changed as a mark
// keeps them. A self-link is none; a link to a concept that is gone stands in no row of concepts. The join is one
// step deep, so a cycle ends by construction.
const reviewCandidatesSQL = `SELECT n.id, n.path, n.type, n.status, n.version, n.updated_at,
		count(*) AS sources_changed, min(s.updated_at) AS oldest_change,
		jsonb_agg(jsonb_build_object('path', s.path, 'version', s.version) ORDER BY s.path) AS sources
	FROM concepts n
	JOIN links l ON l.src_id = n.id AND l.kind = ANY($1::text[])
	JOIN concepts s ON s.id = l.dst_id AND s.bundle_id = n.bundle_id AND s.updated_at > n.updated_at AND s.type <> $2
	WHERE n.bundle_id = $3 AND n.status = ANY($4::text[]) AND n.type <> $2 AND n.id <> s.id
	GROUP BY n.id`

// reviewOpenSQL is a candidate the base still asks about: no mark stands for the revisions it is in — the
// mark's note version and sources being the candidate's own. The mark is looked up by the table's key.
const reviewOpenSQL = `SELECT c.* FROM candidates c
	WHERE NOT EXISTS (SELECT 1 FROM review_marks m
		WHERE m.bundle_id = $3 AND m.path = c.path AND m.note_version = c.version AND m.sources = c.sources)`

// reviewSourceChangedSQL is one page of the open candidates behind a path, each with the version of the note the
// log holds below the one that stands — the newest an import did not write, the one that stood before the change
// — and how many open candidates the base holds. The lateral join is made for the page's rows alone: the limit
// ends it. The count is read from the same walk, behind no path.
const reviewSourceChangedSQL = `WITH candidates AS MATERIALIZED (` + reviewCandidatesSQL + `), open AS MATERIALIZED (` + reviewOpenSQL + `)
	SELECT open.path, open.type, open.status, open.version, open.updated_at, open.sources, open.oldest_change,
		(SELECT count(*) FROM open) AS total, prior.version, prior.data->>'content'
	FROM open
	LEFT JOIN LATERAL (
		SELECT v.version, v.data FROM versions v
		WHERE v.concept_id = open.id AND v.version < open.version AND NOT v.imported
		ORDER BY v.version DESC LIMIT 1
	) prior ON true
	WHERE ($5 = '' OR open.path > $5)
	ORDER BY open.path
	LIMIT $6`

// ReviewSourceChanged answers the candidates of the reason source_changed of one base by path behind after, at
// most limit, and how many the base holds: a candidate marked for the revisions it stands in is none of them.
func (s *Store) ReviewSourceChanged(ctx context.Context, bundleID, after string, limit int) ([]store.ReviewSourceChange, int, error) {
	if limit < 1 {
		return []store.ReviewSourceChange{}, 0, nil
	}
	rows, err := s.db.QueryContext(ctx, reviewSourceChangedSQL, reviewEdgeKinds, okf.TaskType, bundleID, currentStatuses, after, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: the candidates of source_changed: %w", opReview, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.ReviewSourceChange{}
	total := 0
	for rows.Next() {
		var (
			c       store.ReviewSourceChange
			sources []byte
			oldest  time.Time
			prior   struct {
				version sql.NullInt64
				content sql.NullString
			}
		)
		if err := rows.Scan(&c.Path, &c.Type, &c.Status, &c.Version, &c.UpdatedAt, &sources, &oldest, &total,
			&prior.version, &prior.content); err != nil {
			return nil, 0, fmt.Errorf("%s: the candidates of source_changed: %w", opReview, mapErr(err))
		}
		if err := json.Unmarshal(sources, &c.Sources); err != nil {
			return nil, 0, fmt.Errorf("%s: the sources of a candidate: %w", opReview, mapErr(err))
		}
		c.OldestChangeAt = oldest
		if prior.version.Valid {
			c.PriorVersion, c.PriorContent = int(prior.version.Int64), prior.content.String
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("%s: the candidates of source_changed: %w", opReview, mapErr(err))
	}
	return out, total, nil
}

// setReviewMarkSQL writes a mark's row where it stands and brings it in where it does not.
const setReviewMarkSQL = `INSERT INTO review_marks (bundle_id, path, note_version, mark, sources, marked_by, marked_at)
	VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)
	ON CONFLICT (bundle_id, path) DO UPDATE SET note_version = EXCLUDED.note_version, mark = EXCLUDED.mark,
		sources = EXCLUDED.sources, marked_by = EXCLUDED.marked_by, marked_at = EXCLUDED.marked_at`

// reviewMarkDetail is an audit row's detail of a mark: the caller's identifiers, then the note's version, the
// mark and how many sources it was left with.
func reviewMarkDetail(extra map[string]any, version int, mark string, sources int) map[string]any {
	detail := map[string]any{}
	for k, v := range extra {
		detail[k] = v
	}
	detail["version"], detail["mark"], detail["sources"] = version, mark, sources
	return detail
}

// SetReviewMark writes a mark of one candidate and its audit row in one transaction: the row, then the audit row
// by auditRow, last; a row that stands is written over. The note's path is looked up in the base before anything
// is written: a path of another base, or none, is ErrNotFound and writes no row. The store knows no reason: the
// mark's word and the sources' versions are the service's to check.
func (s *Store) SetReviewMark(ctx context.Context, m *store.ReviewMark, audit store.AuditRow) error {
	sources, err := json.Marshal(m.Sources) //nolint:errchkjson // paths and versions
	if err != nil {
		return fmt.Errorf("%s: the sources of a mark: %w", opReview, err)
	}
	return s.transact(ctx, func(tx *sql.Tx) error {
		b, err := bundleOfID(ctx, tx, m.BundleID)
		if err != nil {
			return err
		}
		var standing int
		err = tx.QueryRowContext(ctx, `SELECT version FROM concepts WHERE bundle_id = $1 AND path = $2`, m.BundleID, m.Path).Scan(&standing)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("%s: the note of a mark: %w", opReview, mapErr(err))
		}
		if _, err := tx.ExecContext(ctx, setReviewMarkSQL, m.BundleID, m.Path, m.Version, m.Mark, sources, m.MarkedBy, m.MarkedAt); err != nil {
			return fmt.Errorf("%s: the mark: %w", opReview, mapErr(err))
		}
		return auditRow(ctx, tx, audit, b, m.Path, reviewMarkDetail(audit.Extra, m.Version, m.Mark, len(m.Sources)))
	})
}

// ClearReviewMark deletes the mark of the note's path in the base and writes its audit row in the same
// transaction. A mark gone meanwhile is ErrNotFound and writes no row.
func (s *Store) ClearReviewMark(ctx context.Context, bundleID, path string, audit store.AuditRow) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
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
